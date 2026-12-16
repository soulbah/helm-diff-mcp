package adapter

import (
	"bytes"

	"github.com/databus23/helm-diff/v3/diff"
	"github.com/databus23/helm-diff/v3/manifest"
	"github.com/mgutz/ansi"
)

func renderNativeDiff(oldIndex, newIndex map[string]*manifest.MappingResult) string {
	options := &diff.Options{
		OutputFormat:  "diff",
		OutputContext: -1,
		ShowSecrets:   false,
	}
	options.IgnoreDiffToolEnvVar()
	ansi.DisableColors(true)

	var output bytes.Buffer
	diff.Manifests(oldIndex, newIndex, options, &output)
	return output.String()
}

func cloneManifestIndex(index map[string]*manifest.MappingResult) map[string]*manifest.MappingResult {
	cloned := make(map[string]*manifest.MappingResult, len(index))
	for key, entry := range index {
		if entry == nil {
			cloned[key] = nil
			continue
		}
		copy := *entry
		cloned[key] = &copy
	}
	return cloned
}
