package httpapi

import (
	"net/http"

	"solvio-agent/internal/config"
)

type healthLiveResponse struct {
	Status string `json:"status"`
}

type healthReadyResponse struct {
	Status        string               `json:"status"`
	Agent         string               `json:"agent"`
	ExecutionMode config.ExecutionMode `json:"executionMode"`
	RunnerReady   bool                 `json:"runnerReady"`
	Missing       []string             `json:"missing,omitempty"`
}

func newHealthLiveHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, healthLiveResponse{Status: "ok"})
	}
}

func newHealthReadyHandler(execMode config.ExecutionMode, checkReady func() (bool, []string), runnerReady func() bool) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		rReady := runnerReady != nil && runnerReady()
		ok := false
		var missing []string
		if checkReady != nil {
			ok, missing = checkReady()
		}
		if !rReady && !contains(missing, "ADK_RUNNER") {
			missing = append(missing, "ADK_RUNNER")
		}
		if !ok || !rReady {
			writeJSON(w, http.StatusServiceUnavailable, healthReadyResponse{
				Status:        "not_ready",
				Agent:         "kito",
				ExecutionMode: execMode,
				RunnerReady:   rReady,
				Missing:       missing,
			})
			return
		}
		writeJSON(w, http.StatusOK, healthReadyResponse{
			Status:        "ready",
			Agent:         "kito",
			ExecutionMode: execMode,
			RunnerReady:   true,
		})
	}
}

func contains(list []string, target string) bool {
	for _, s := range list {
		if s == target {
			return true
		}
	}
	return false
}
