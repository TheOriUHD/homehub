package api

import (
	"context"
	"strings"
	"sync"
	"time"

	"golang.org/x/time/rate"

	"github.com/TheOriUHD/homehub/internal/httpctx"
)

// demoUsername is the account a demo server seeds (internal/demo).
const demoUsername = "demo"

// demoLimits bound how fast demo tokens are handed out: per address, and
// overall, since each one is a session row until the demo restarts.
type demoLimits struct {
	mu     sync.Mutex
	perIP  map[string]*rate.Limiter
	global *rate.Limiter
	swept  time.Time
}

func (l *demoLimits) allow(ip string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.perIP == nil || time.Since(l.swept) > time.Hour {
		l.perIP, l.swept = map[string]*rate.Limiter{}, time.Now()
	}
	lim, ok := l.perIP[ip]
	if !ok {
		lim = rate.NewLimiter(rate.Every(10*time.Second), 5)
		l.perIP[ip] = lim
	}
	return lim.Allow() && l.global.Allow()
}

// SetDemo marks this server as a read-only demo (`homehub demo`).
func (s *Server) SetDemo(on bool) {
	s.demo = on
	if on {
		s.demoLimits = &demoLimits{global: rate.NewLimiter(rate.Every(time.Second), 60)}
	}
}

// CreateDemoToken signs an app in to the demo account. Only a demo server
// has it; a real instance answers 404 as if the route did not exist.
func (s *Server) CreateDemoToken(ctx context.Context, req CreateDemoTokenRequestObject) (CreateDemoTokenResponseObject, error) {
	if !s.demo {
		return CreateDemoToken404JSONResponse{notFoundErr("route")}, nil
	}
	r := httpctx.Request(ctx)
	ip := ClientIP(r)
	if !s.demoLimits.allow(ip) {
		return CreateDemoToken429JSONResponse{TooManyRequestsJSONResponse(errBody("rate_limited", "too many demo sign-ins; try again in a minute"))}, nil
	}
	user, err := s.store.GetUserByUsername(ctx, demoUsername)
	if err != nil {
		return nil, err
	}
	name, platform, model := "Demo device", "", ""
	if b := req.Body; b != nil {
		if b.Name != nil && strings.TrimSpace(*b.Name) != "" {
			name = strings.TrimSpace(*b.Name)
		}
		if b.Platform != nil {
			platform = string(*b.Platform)
		}
		if b.Model != nil {
			model = strings.TrimSpace(*b.Model)
		}
	}
	if len(name) > 100 {
		name = name[:100]
	}
	if len(model) > 100 {
		model = model[:100]
	}
	token, sess, err := s.auth.IssueDeviceSession(ctx, user.ID, ip, r.UserAgent(), name, platform, model)
	if err != nil {
		return nil, err
	}
	return CreateDemoToken201JSONResponse{Id: sess.ID, Token: token, Name: name}, nil
}
