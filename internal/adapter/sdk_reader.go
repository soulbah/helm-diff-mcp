package adapter

import (
	"errors"
	"strings"

	"helm.sh/helm/v4/pkg/action"
	"helm.sh/helm/v4/pkg/cli"
	"helm.sh/helm/v4/pkg/release"
)

type deployedSnapshot struct {
	Revision int    `json:"revision"`
	Manifest []byte `json:"manifest"`
}

func readDeployedSDK(r *Release) (deployedSnapshot, error) {
	settings := cli.New()
	settings.KubeConfig = r.Kubeconfig
	settings.KubeContext = r.Context
	settings.SetNamespace(r.Namespace)
	config := action.NewConfiguration()
	if err := config.Init(settings.RESTClientGetter(), r.Namespace, "secret"); err != nil {
		return deployedSnapshot{}, errors.New("cannot initialize release reader")
	}
	history, err := action.NewHistory(config).Run(r.Name)
	if err != nil {
		return deployedSnapshot{}, errors.New("cannot read deployed release")
	}
	var revision int
	for _, entry := range history {
		a, err := release.NewAccessor(entry)
		if err != nil {
			return deployedSnapshot{}, errors.New("invalid release history")
		}
		if a.Status() == "deployed" {
			if revision != 0 || a.Version() <= 0 {
				return deployedSnapshot{}, errors.New("ambiguous deployed release")
			}
			revision = a.Version()
		}
	}
	if revision == 0 {
		return deployedSnapshot{}, errors.New("no deployed release revision found")
	}
	getter := action.NewGet(config)
	getter.Version = revision
	entry, err := getter.Run(r.Name)
	if err != nil {
		return deployedSnapshot{}, errors.New("cannot read deployed release")
	}
	a, err := release.NewAccessor(entry)
	if err != nil || a.Version() != revision || a.Status() != "deployed" {
		return deployedSnapshot{}, errors.New("deployed release changed")
	}
	var result strings.Builder
	result.WriteString(a.Manifest())
	for _, hook := range a.Hooks() {
		h, err := release.NewHookAccessor(hook)
		if err != nil {
			return deployedSnapshot{}, errors.New("invalid release hooks")
		}
		result.WriteString("\n---\n")
		result.WriteString(h.Manifest())
		if result.Len() > 4<<20 {
			return deployedSnapshot{}, errors.New("release exceeds limits")
		}
	}
	if result.Len() > 4<<20 {
		return deployedSnapshot{}, errors.New("release exceeds limits")
	}
	return deployedSnapshot{Revision: revision, Manifest: []byte(result.String())}, nil
}
