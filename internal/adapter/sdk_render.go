package adapter

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/databus23/helm-diff/v3/diff"
	"github.com/databus23/helm-diff/v3/manifest"
	"go.yaml.in/yaml/v3"
	"helm.sh/helm/v4/pkg/action"
	chartapi "helm.sh/helm/v4/pkg/chart"
	"helm.sh/helm/v4/pkg/chart/common"
	commonutil "helm.sh/helm/v4/pkg/chart/common/util"
	"helm.sh/helm/v4/pkg/chart/loader/archive"
	"helm.sh/helm/v4/pkg/chart/v2/loader"
	chartutil "helm.sh/helm/v4/pkg/chart/v2/util"
	"helm.sh/helm/v4/pkg/engine"
	"helm.sh/helm/v4/pkg/ignore"
)

type sdkChart map[string][]byte

type sdkRequest struct {
	Baseline         sdkChart `json:"baseline,omitempty"`
	BaselineManifest []byte   `json:"baseline_manifest,omitempty"`
	Candidate        sdkChart `json:"candidate"`
	Values           [][]byte `json:"values,omitempty"`
	Name             string   `json:"name"`
	Namespace        string   `json:"namespace"`
	Revision         int      `json:"revision"`
	Upgrade          bool     `json:"upgrade"`
}

type chartFileInfo struct {
	name string
	dir  bool
}

func (i chartFileInfo) Name() string { return path.Base(i.name) }
func (i chartFileInfo) Size() int64  { return 0 }
func (i chartFileInfo) Mode() fs.FileMode {
	if i.dir {
		return fs.ModeDir | 0700
	}
	return 0600
}
func (i chartFileInfo) ModTime() time.Time { return time.Time{} }
func (i chartFileInfo) IsDir() bool        { return i.dir }
func (i chartFileInfo) Sys() any           { return nil }

func renderSDK(ctx context.Context, files sdkChart, values [][]byte, req sdkRequest) ([]byte, error) {
	if len(files) == 0 || len(files) > maxFiles || len(values) > maxValues {
		return nil, errors.New("invalid chart")
	}
	rules := ignore.Empty()
	if content, ok := files[".helmignore"]; ok {
		var err error
		rules, err = ignore.Parse(bytes.NewReader(content))
		if err != nil {
			return nil, errors.New("invalid chart ignore rules")
		}
	}
	rules.AddDefaults()
	names := make([]string, 0, len(files))
	var size int64
	for name, content := range files {
		if name == "." || !fs.ValidPath(name) || strings.Contains(name, `\`) || strings.Count(name, "/") >= maxDepth {
			return nil, errors.New("invalid chart path")
		}
		size += int64(len(content))
		if size > maxBytes {
			return nil, errors.New("chart exceeds limits")
		}
		names = append(names, name)
	}
	sort.Strings(names)
	var buffered []*archive.BufferedFile
	for _, name := range names {
		if ctx.Err() != nil {
			return nil, errors.New("render cancelled")
		}
		ignored := false
		for parent := path.Dir(name); parent != "."; parent = path.Dir(parent) {
			if rules.Ignore(parent, chartFileInfo{name: parent, dir: true}) {
				ignored = true
				break
			}
		}
		if ignored || rules.Ignore(name, chartFileInfo{name: name}) {
			continue
		}
		buffered = append(buffered, &archive.BufferedFile{Name: name, Data: bytes.TrimPrefix(files[name], []byte{0xef, 0xbb, 0xbf})})
	}
	budget := archive.NewBudgetedReader(maxBytes-size, maxFiles-len(files))
	chart, err := loader.LoadFilesWithBudget(buffered, budget)
	if err != nil {
		return nil, errors.New("cannot load chart")
	}
	accessor, err := chartapi.NewAccessor(chart)
	if err != nil || action.CheckDependencies(chart, accessor.MetaDependencies()) != nil {
		return nil, errors.New("chart dependencies are missing")
	}
	merged := map[string]any{}
	for _, content := range values {
		size += int64(len(content))
		if size > maxBytes {
			return nil, errors.New("values exceed limits")
		}
		v, err := loader.LoadValues(bytes.NewReader(content))
		if err != nil {
			return nil, errors.New("invalid values")
		}
		merged = loader.MergeMaps(merged, v)
	}
	if err := chartutil.ProcessDependencies(chart, merged); err != nil {
		return nil, errors.New("cannot process chart dependencies")
	}
	if err := validateSchemaReferences(chart); err != nil {
		return nil, err
	}
	if chart.Metadata.KubeVersion != "" && !chartutil.IsCompatibleRange(chart.Metadata.KubeVersion, common.DefaultCapabilities.KubeVersion.String()) {
		return nil, errors.New("chart requires a different Kubernetes version")
	}
	options := common.ReleaseOptions{Name: req.Name, Namespace: req.Namespace, Revision: req.Revision, IsUpgrade: req.Upgrade, IsInstall: !req.Upgrade}
	renderValues, err := commonutil.ToRenderValues(chart, merged, options, nil)
	if err != nil {
		return nil, errors.New("invalid chart values")
	}
	output, err := (engine.Engine{EnableDNS: false}).RenderWithContext(ctx, chart, renderValues)
	if err != nil {
		return nil, errors.New("chart rendering failed")
	}
	keys := make([]string, 0, len(output))
	for name := range output {
		if !strings.HasSuffix(name, "/NOTES.txt") {
			keys = append(keys, name)
		}
	}
	sort.Strings(keys)
	var result bytes.Buffer
	for _, name := range keys {
		if result.Len()+len("---\n# Source: \n")+len(name)+len(output[name])+1 > 4<<20 {
			return nil, errors.New("rendered output exceeds limits")
		}
		fmt.Fprintf(&result, "---\n# Source: %s\n%s\n", name, output[name])
	}
	return result.Bytes(), nil
}

func compareSDK(ctx context.Context, req sdkRequest) (Summary, error) {
	old := req.BaselineManifest
	if req.Baseline != nil {
		var err error
		old, err = renderSDK(ctx, req.Baseline, req.Values, req)
		if err != nil {
			return Summary{}, err
		}
	}
	current, err := renderSDK(ctx, req.Candidate, req.Values, req)
	if err != nil {
		return Summary{}, err
	}
	if err := validateManifests(old); err != nil {
		return Summary{}, err
	}
	if err := validateManifests(current); err != nil {
		return Summary{}, err
	}
	options := &diff.Options{OutputFormat: "structured"}
	options.IgnoreDiffToolEnvVar()
	oldIndex := manifest.Parse(old, req.Namespace, false, manifest.Helm3TestHook, manifest.Helm2TestSuccessHook)
	newIndex := manifest.Parse(current, req.Namespace, false, manifest.Helm3TestHook, manifest.Helm2TestSuccessHook)
	nativeOldIndex := cloneManifestIndex(oldIndex)
	nativeNewIndex := cloneManifestIndex(newIndex)
	report, err := diff.ManifestReport(oldIndex, newIndex, options)
	if err != nil {
		return Summary{}, errors.New("comparison failed")
	}
	summary, err := summarizeSDKReport(report)
	if err != nil {
		return Summary{}, err
	}
	summary.DiffText = renderNativeDiff(nativeOldIndex, nativeNewIndex)
	return summary, nil
}

func validateSchemaReferences(chart chartapi.Charter) error {
	accessor, err := chartapi.NewAccessor(chart)
	if err != nil {
		return errors.New("invalid chart schema")
	}
	if schema := accessor.Schema(); len(schema) != 0 {
		var document any
		if err := json.Unmarshal(schema, &document); err != nil {
			return errors.New("invalid chart schema")
		}
		if hasExternalSchemaReference(document) {
			return errors.New("external chart schema references are not supported")
		}
	}
	for _, dependency := range accessor.Dependencies() {
		if err := validateSchemaReferences(dependency); err != nil {
			return err
		}
	}
	return nil
}

func hasExternalSchemaReference(value any) bool {
	switch node := value.(type) {
	case map[string]any:
		for _, key := range []string{"$ref", "$dynamicRef", "$recursiveRef"} {
			if reference, ok := node[key].(string); ok && reference != "" && !strings.HasPrefix(reference, "#") {
				return true
			}
		}
		for _, child := range node {
			if hasExternalSchemaReference(child) {
				return true
			}
		}
	case []any:
		for _, child := range node {
			if hasExternalSchemaReference(child) {
				return true
			}
		}
	}
	return false
}

func validateManifests(data []byte) error {
	for _, part := range strings.Split("\n"+string(data), "\n---\n") {
		decoder := yaml.NewDecoder(strings.NewReader(part))
		var object map[string]any
		if err := decoder.Decode(&object); err != nil && err != io.EOF {
			return errors.New("invalid rendered manifest")
		}
		var extra any
		if err := decoder.Decode(&extra); err != io.EOF {
			return errors.New("unsupported manifest separator")
		}
		if object != nil && !validManifestObject(object) {
			return errors.New("incomplete rendered manifest")
		}
	}
	return nil
}

func validManifestObject(object map[string]any) bool {
	version, vok := object["apiVersion"].(string)
	kind, kok := object["kind"].(string)
	if !vok || !kok || strings.TrimSpace(version) == "" || strings.TrimSpace(kind) == "" {
		return false
	}
	if strings.HasSuffix(kind, "List") {
		items, ok := object["items"].([]any)
		if !ok {
			return false
		}
		for _, raw := range items {
			item, ok := raw.(map[string]any)
			if !ok || !validManifestObject(item) {
				return false
			}
		}
		return true
	}
	metadata, ok := object["metadata"].(map[string]any)
	if !ok {
		return false
	}
	name, ok := metadata["name"].(string)
	return ok && strings.TrimSpace(name) != ""
}

func summarizeSDKReport(report *diff.Report) (Summary, error) {
	summary := Summary{Resources: make([]ResourceChange, 0, len(report.Entries))}
	for index, raw := range report.Entries {
		kind, changeType, suppressed := raw.Kind, raw.ChangeType, true
		var changes []diff.FieldChange
		if raw.Structured != nil {
			kind = raw.Structured.Kind
			changeType = raw.Structured.ChangeType
			suppressed = raw.Structured.ChangesSuppressed
			changes = raw.Structured.Changes
		}
		resource := ResourceChange{Index: index + 1, Kind: safeKind(kind), Fields: []FieldChange{}}
		switch changeType {
		case "ADD":
			summary.Added++
			resource.Action = "add"
		case "MODIFY", "MODIFY_SUPPRESSED":
			summary.Modified++
			resource.Action = "modify"
		case "REMOVE":
			summary.Removed++
			resource.Action = "remove"
		default:
			return Summary{}, errors.New("unsupported comparison result")
		}
		resource.FieldsOmitted = resource.Action != "modify" || suppressed ||
			changeType == "MODIFY_SUPPRESSED" || resource.Kind == "Secret" || resource.Kind == "Other"
		for _, change := range changes {
			field := safeField(change.Path, change.Field)
			if resource.Kind == "Secret" || resource.Kind == "Other" || suppressed ||
				changeType == "MODIFY_SUPPRESSED" || field == "" ||
				(change.Change != "add" && change.Change != "remove" && change.Change != "replace") {
				resource.FieldsOmitted = true
				continue
			}
			resource.Fields = append(resource.Fields, FieldChange{Field: field, Action: change.Change})
		}
		summary.Resources = append(summary.Resources, resource)
	}
	summary.Changed = len(summary.Resources) != 0
	return summary, nil
}
