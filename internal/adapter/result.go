package adapter

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"unicode/utf8"
)

type Summary struct {
	Changed         bool             `json:"changed"`
	Added           int              `json:"added"`
	Modified        int              `json:"modified"`
	Removed         int              `json:"removed"`
	Resources       []ResourceChange `json:"resources"`
	ReleaseRevision int              `json:"release_revision,omitempty"`
	DiffText        string           `json:"diff,omitempty"`
}

type ResourceChange struct {
	Index         int           `json:"index"`
	Kind          string        `json:"kind"`
	Action        string        `json:"action"`
	Fields        []FieldChange `json:"fields"`
	FieldsOmitted bool          `json:"fields_omitted"`
}

type FieldChange struct {
	Field  string `json:"field"`
	Action string `json:"action"`
}

var containerPath = regexp.MustCompile(`^spec\.template\.spec\.(containers|initContainers)\[[0-9]+\]$`)

func decodeWorkerSummary(data []byte) (Summary, error) {
	type fieldWire struct {
		Field  *string `json:"field"`
		Action *string `json:"action"`
	}
	type resourceWire struct {
		Index         *int         `json:"index"`
		Kind          *string      `json:"kind"`
		Action        *string      `json:"action"`
		Fields        *[]fieldWire `json:"fields"`
		FieldsOmitted *bool        `json:"fields_omitted"`
	}
	var wire struct {
		Changed   *bool           `json:"changed"`
		Added     *int            `json:"added"`
		Modified  *int            `json:"modified"`
		Removed   *int            `json:"removed"`
		Resources *[]resourceWire `json:"resources"`
		DiffText  string          `json:"diff,omitempty"`
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&wire); err != nil || wire.Changed == nil || wire.Added == nil ||
		wire.Modified == nil || wire.Removed == nil || wire.Resources == nil {
		return Summary{}, errors.New("invalid comparison result")
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return Summary{}, errors.New("invalid comparison result")
	}
	result := Summary{Changed: *wire.Changed, Added: *wire.Added, Modified: *wire.Modified, Removed: *wire.Removed, Resources: make([]ResourceChange, 0, len(*wire.Resources))}
	if len(wire.DiffText) > 4<<20 || !utf8.ValidString(wire.DiffText) || (!result.Changed && wire.DiffText != "") {
		return Summary{}, errors.New("invalid comparison result")
	}
	result.DiffText = wire.DiffText
	added, modified, removed := 0, 0, 0
	for i, raw := range *wire.Resources {
		if raw.Index == nil || raw.Kind == nil || raw.Action == nil || raw.Fields == nil || raw.FieldsOmitted == nil {
			return Summary{}, errors.New("invalid comparison result")
		}
		resource := ResourceChange{Index: *raw.Index, Kind: *raw.Kind, Action: *raw.Action, FieldsOmitted: *raw.FieldsOmitted, Fields: make([]FieldChange, 0, len(*raw.Fields))}
		if resource.Index != i+1 || resource.Kind != safeKind(resource.Kind) {
			return Summary{}, errors.New("invalid comparison result")
		}
		for _, rawField := range *raw.Fields {
			if rawField.Field == nil || rawField.Action == nil {
				return Summary{}, errors.New("invalid comparison result")
			}
			resource.Fields = append(resource.Fields, FieldChange{Field: *rawField.Field, Action: *rawField.Action})
		}
		switch resource.Action {
		case "add":
			added++
		case "modify":
			modified++
		case "remove":
			removed++
		default:
			return Summary{}, errors.New("invalid comparison result")
		}
		if (resource.Action != "modify" || resource.Kind == "Secret" || resource.Kind == "Other") &&
			(!resource.FieldsOmitted || len(resource.Fields) != 0) {
			return Summary{}, errors.New("invalid comparison result")
		}
		for _, field := range resource.Fields {
			switch field.Field {
			case "spec.replicas", "spec.type", "spec.template.spec.containers[].image", "spec.template.spec.initContainers[].image":
			default:
				return Summary{}, errors.New("invalid comparison result")
			}
			if field.Action != "add" && field.Action != "remove" && field.Action != "replace" {
				return Summary{}, errors.New("invalid comparison result")
			}
		}
		result.Resources = append(result.Resources, resource)
	}
	if result.Added != added || result.Modified != modified || result.Removed != removed || result.Changed != (len(result.Resources) != 0) {
		return Summary{}, errors.New("invalid comparison result")
	}
	return result, nil
}

func summarize(output []byte, code int) (Summary, error) {
	var result Summary
	var entries []struct {
		Kind       string `json:"kind"`
		ChangeType string `json:"changeType"`
		Suppressed bool   `json:"changesSuppressed"`
		Changes    []struct {
			Path   string `json:"path"`
			Field  string `json:"field"`
			Change string `json:"change"`
		} `json:"changes"`
	}
	if err := json.Unmarshal(output, &entries); err != nil || entries == nil {
		return result, errors.New("invalid comparison result")
	}
	result.Resources = make([]ResourceChange, 0, len(entries))
	for i, entry := range entries {
		r := ResourceChange{Index: i + 1, Kind: safeKind(entry.Kind), Fields: []FieldChange{}}
		switch entry.ChangeType {
		case "ADD":
			result.Added++
			r.Action = "add"
		case "MODIFY", "MODIFY_SUPPRESSED":
			result.Modified++
			r.Action = "modify"
		case "REMOVE":
			result.Removed++
			r.Action = "remove"
		default:
			return Summary{}, errors.New("unsupported comparison result")
		}
		r.FieldsOmitted = r.Action != "modify" || entry.Suppressed || entry.ChangeType == "MODIFY_SUPPRESSED" || r.Kind == "Secret" || r.Kind == "Other"
		for _, change := range entry.Changes {
			field := safeField(change.Path, change.Field)
			if r.Kind == "Secret" || r.Kind == "Other" || entry.Suppressed || entry.ChangeType == "MODIFY_SUPPRESSED" || field == "" || (change.Change != "add" && change.Change != "remove" && change.Change != "replace") {
				r.FieldsOmitted = true
				continue
			}
			r.Fields = append(r.Fields, FieldChange{Field: field, Action: change.Change})
		}
		result.Resources = append(result.Resources, r)
	}
	result.Changed = len(entries) != 0
	if result.Changed != (code == 2) {
		return Summary{}, errors.New("inconsistent comparison result")
	}
	return result, nil
}

func safeKind(kind string) string {
	switch kind {
	case "Secret", "ConfigMap", "Deployment", "StatefulSet", "DaemonSet", "Service", "Ingress", "Job", "CronJob", "ServiceAccount", "PersistentVolumeClaim":
		return kind
	default:
		return "Other"
	}
}

func safeField(path, field string) string {
	if path == "spec" && field == "replicas" {
		return "spec.replicas"
	}
	if path == "spec" && field == "type" {
		return "spec.type"
	}
	if field == "image" && containerPath.MatchString(path) {
		return "spec.template.spec." + containerPath.FindStringSubmatch(path)[1] + "[].image"
	}
	return ""
}
