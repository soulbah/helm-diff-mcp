package adapter

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
)

type sdkWorkerRequest struct {
	Release *Release    `json:"release,omitempty"`
	Diff    *sdkRequest `json:"diff,omitempty"`
}

func RunSDKWorker(mode string) error {
	if mode == "diff" && installWorkerLimits() != nil {
		return errors.New("worker limits unavailable")
	}
	var request sdkWorkerRequest
	decoder := json.NewDecoder(io.LimitReader(os.Stdin, 192<<20))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil {
		return errors.New("invalid worker request")
	}
	var response any
	switch mode {
	case "read":
		if request.Release == nil || request.Diff != nil {
			return errors.New("invalid worker request")
		}
		result, err := readDeployedSDK(request.Release)
		if err != nil {
			return err
		}
		response = result
	case "diff":
		if request.Release != nil || request.Diff == nil {
			return errors.New("invalid worker request")
		}
		result, err := compareSDK(context.Background(), *request.Diff)
		if err != nil {
			return err
		}
		response = result
	default:
		return errors.New("invalid worker mode")
	}
	return json.NewEncoder(os.Stdout).Encode(response)
}
