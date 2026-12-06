package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/red-copilot/harness/internal/workbench"
	"github.com/red-copilot/harness/internal/workbench/auth"
	"github.com/red-copilot/harness/internal/workbench/store"
)

// Controller is the write boundary exposed to the HTTP control plane. All Run
// mutations are implemented by workbench.Supervisor and ultimately enter the
// kernel through Runner.Start/StartWithID/Resume/Cancel.
type Controller interface {
	Start(context.Context, auth.Principal, workbench.StartRequest) (workbench.StartResult, error)
	Cancel(context.Context, string) error
	Resume(context.Context, string, string) error
	InjectHint(context.Context, string, string) error
	InterruptRun(context.Context, string) error
	Sidecar() *store.FileStore
}

// ControlOptions configures authenticated workbench mode.
type ControlOptions struct {
	Authenticator *auth.Authenticator
	Sessions      *auth.SessionManager
	Secure        bool
	LeasePath     string
	Version       string
}

// WithControl enables write routes. New keeps the historical read-only
// behavior; callers must opt in explicitly at composition time.
func (s *Server) WithControl(controller Controller, options ControlOptions) (*Server, error) {
	if controller == nil {
		return nil, errors.New("workbench controller is required")
	}
	if options.Authenticator == nil {
		return nil, errors.New("control mode requires an authenticator")
	}
	if controller.Sidecar() == nil {
		return nil, errors.New("control mode requires a workbench sidecar")
	}
	if options.Sessions == nil {
		var err error
		options.Sessions, err = auth.NewSessionManager(8*time.Hour, 30*time.Minute, options.Secure)
		if err != nil {
			return nil, err
		}
	}
	s.control = controller
	s.authenticator = options.Authenticator
	s.sessions = options.Sessions
	s.secure = options.Secure
	s.leasePath = options.LeasePath
	if options.Version != "" {
		s.version = options.Version
	}
	return s, nil
}

// WithReadAuth enables authenticated read-only mode for non-loopback
// deployments without registering write routes.
func (s *Server) WithReadAuth(authenticator *auth.Authenticator, sessions *auth.SessionManager, secure bool, leasePath string) (*Server, error) {
	if authenticator == nil {
		return nil, errors.New("read authentication requires an authenticator")
	}
	if sessions == nil {
		var err error
		sessions, err = auth.NewSessionManager(8*time.Hour, 30*time.Minute, secure)
		if err != nil {
			return nil, err
		}
	}
	s.authenticator = authenticator
	s.sessions = sessions
	s.secure = secure
	s.leasePath = leasePath
	return s, nil
}

func (s *Server) writeControllerError(w http.ResponseWriter, err error) {
	var coded *workbench.Error
	if errors.As(err, &coded) {
		status, code := controlStatus(coded.Code)
		if coded.RetryAfter > 0 {
			w.Header().Set("Retry-After", strconv.Itoa(coded.RetryAfter))
		}
		writeErrorCode(w, status, code, coded.Message)
		return
	}
	writeErrorCode(w, http.StatusInternalServerError, codeInternal, "control plane request failed")
}

func controlStatus(code string) (int, string) {
	switch code {
	case "invalid_request":
		return http.StatusBadRequest, code
	case "unauthorized":
		return http.StatusUnauthorized, code
	case "forbidden", "csrf_failed":
		return http.StatusForbidden, code
	case "not_found":
		return http.StatusNotFound, code
	case "conflict", "run_not_live", "chain_invalid":
		return http.StatusConflict, code
	case "capacity_exhausted":
		return http.StatusServiceUnavailable, code
	default:
		return http.StatusInternalServerError, codeInternal
	}
}
