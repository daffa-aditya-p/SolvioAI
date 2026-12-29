package httpapi

import (
	"net/http"

	"solvio-agent/internal/agent"
	"solvio-agent/internal/config"
	"solvio-agent/internal/schemas"
	"solvio-agent/internal/web"
)

// Dependencies supplies the collaborators wired into NewHandler.
type Dependencies struct {
	Config         config.Config
	Metrics        *agent.Metrics
	Dispatch       DispatchFuncs
	CheckReady     func() (bool, []string)
	RunnerReady    func() bool
	ProviderStatus func() []agent.ProviderStatusSnapshot
}

// NewHandler constructs the pure stdlib http.Handler shared across
// cmd/agent/main.go, root main.go (Vercel), and httptest servers.
func NewHandler(deps Dependencies) http.Handler {
	mux := http.NewServeMux()

	dispatch := &dispatchHandler{
		ready:       deps.CheckReady,
		runnerReady: deps.RunnerReady,
		execMode:    deps.Config.AgentExecutionMode,
		holdStream:  deps.Config.AgentHoldStream,
		keepalive:   deps.Config.AgentHoldKeepalive,
		dispatchFn:  deps.Dispatch,
	}

	mux.Handle("POST /internal/v1/agent-runs", requireCoreServiceKey(deps.Config.CoreToAgentSecret, dispatch))
	mux.HandleFunc("/internal/v1/agent-runs", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Allow", http.MethodPost)
		reqID := inboundRequestID(r)
		w.Header().Set("X-Request-Id", reqID)
		writeError(w, http.StatusMethodNotAllowed, schemas.ErrorCode("METHOD_NOT_ALLOWED"), "Method not allowed; use POST", nil, reqID)
	})
	mux.HandleFunc("GET /health/live", newHealthLiveHandler())
	mux.HandleFunc("GET /health/ready", newHealthReadyHandler(deps.Config.AgentExecutionMode, deps.CheckReady, deps.RunnerReady))
	mux.HandleFunc("GET /api/meta", newMetaHandler(deps.Config, deps.Metrics, deps.CheckReady, deps.ProviderStatus))
	webHandler := web.Handler()
	mux.Handle("GET /{$}", webHandler)
	mux.Handle("GET /index.html", webHandler)
	mux.Handle("GET /styles.css", webHandler)
	mux.Handle("GET /app.js", webHandler)

	return securityHeadersMiddleware(mux)
}

func securityHeadersMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		next.ServeHTTP(w, r)
	})
}
