package adapter

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
)

func (a *Adapter) compare(ctx context.Context, name, source, commit string) (result Summary, err error) {
	target, ok := a.config.Targets[name]
	if !ok {
		return result, errors.New("unknown target")
	}
	if source == "" {
		source = "local"
	}
	if target.Sandbox != nil && source != "local" {
		return result, errors.New("unsupported comparison source")
	}
	if target.Release == nil {
		if source != "local" || commit != "" {
			return result, errors.New("unsupported comparison source")
		}
	} else if (source != "local" && source != "git") || (source == "local" && commit != "") ||
		(source == "git" && !allowedCommit(target.Release.Git, commit)) {
		return result, errors.New("unsupported or unauthorized comparison source")
	}
	select {
	case a.slot <- struct{}{}:
		defer func() { <-a.slot }()
	default:
		return result, errors.New("comparison already in progress")
	}
	ctx, cancel := context.WithTimeout(ctx, a.config.timeout())
	defer cancel()
	tmp, err := os.MkdirTemp("", "helm-diff-mcp-")
	if err != nil {
		return result, errors.New("cannot create temporary workspace")
	}
	defer func() {
		if os.RemoveAll(tmp) != nil {
			result = Summary{}
			err = errors.New("cannot clean temporary workspace")
		}
	}()
	req := sdkRequest{Name: "release", Revision: 1}
	if target.Sandbox != nil {
		req.Candidate, req.Values, err = a.readSandboxMemory(ctx, target.Sandbox, target.Candidate, target.Values)
	} else if source == "git" {
		req.Candidate, err = a.snapshotCommit(ctx, target.Release.Git, commit, tmp)
		if err == nil {
			req.Values, err = a.commitValues(ctx, target.Release.Git, commit, target.Values, tmp)
		}
	} else {
		req.Candidate, err = snapshotMemory(ctx, target.Candidate)
		if err == nil {
			req.Values, err = hostValues(ctx, target.Values)
		}
	}
	if err != nil {
		return result, err
	}
	if target.Release == nil {
		if target.Sandbox != nil {
			req.Baseline, _, err = a.readSandboxMemory(ctx, target.Sandbox, target.Baseline, nil)
		} else {
			req.Baseline, err = snapshotMemory(ctx, target.Baseline)
		}
		if err != nil {
			return result, err
		}
	} else {
		req.Name, req.Namespace, req.Upgrade = target.Release.Name, target.Release.Namespace, true
		var current deployedSnapshot
		current, err = a.readReleaseWorker(ctx, target.Release, tmp)
		if err != nil {
			return result, err
		}
		req.BaselineManifest = current.Manifest
		req.Revision = current.Revision + 1
		result.ReleaseRevision = current.Revision
	}
	out, err := a.worker(ctx, "diff", sdkWorkerRequest{Diff: &req}, tmp)
	if err != nil {
		return Summary{}, errors.New("comparison worker failed")
	}
	revision := result.ReleaseRevision
	result, err = decodeWorkerSummary(out)
	if err != nil {
		return Summary{}, errors.New("invalid comparison result")
	}
	if target.Release != nil {
		current, err := a.readReleaseWorker(ctx, target.Release, tmp)
		if err != nil || current.Revision != revision {
			return Summary{}, errors.New("deployed release changed during comparison")
		}
		result.ReleaseRevision = revision
	}
	return result, nil
}

func (a *Adapter) readReleaseWorker(ctx context.Context, release *Release, tmp string) (deployedSnapshot, error) {
	out, err := a.worker(ctx, "read", sdkWorkerRequest{Release: release}, tmp)
	if err != nil {
		return deployedSnapshot{}, errors.New("cannot read deployed release")
	}
	var result deployedSnapshot
	decoder := json.NewDecoder(bytes.NewReader(out))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&result); err != nil || result.Revision <= 0 || result.Manifest == nil || len(result.Manifest) > 4<<20 {
		return deployedSnapshot{}, errors.New("invalid deployed release")
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return deployedSnapshot{}, errors.New("invalid deployed release")
	}
	return result, nil
}
