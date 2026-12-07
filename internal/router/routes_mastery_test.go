package router

import (
	"net/http"
	"testing"

	"github.com/Tencent/WeKnora/internal/handler"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// The mastery paths are wired once, each behind a role guard, and none is
// declared for a scoped API key: a path is its builder's own, and only a
// signed-in session carries that identity.
func TestMasteryPathRoutesAreGuarded(t *testing.T) {
	gin.SetMode(gin.TestMode)
	g := &rbacGuards{}
	r := gin.New()
	RegisterMasteryPathRoutes(r.Group("/api/v1"), &handler.MasteryPathHandler{}, g)
	// One unrelated declared policy gives the authorizer something to hold,
	// so "not declared" below is a lookup and not an absent registry.
	g.apiKeyRoute(r.Group("/api/v1"), http.MethodGet, "/unrelated", apiKeyFullAccess(),
		func(*gin.Context) {})
	g.assertAPIKeyPoliciesMatchRoutes(r)

	want := map[string]bool{
		"POST /api/v1/mastery/paths/draft":                      true,
		"GET /api/v1/mastery/paths":                             true,
		"GET /api/v1/mastery/paths/:id":                         true,
		"POST /api/v1/mastery/paths/:id/activate":               true,
		"POST /api/v1/mastery/paths/:id/sessions":               true,
		"DELETE /api/v1/mastery/paths/:id/sessions/:session_id": true,
	}
	for _, route := range r.Routes() {
		if route.Path == "/api/v1/unrelated" {
			continue
		}
		key := route.Method + " " + route.Path
		require.True(t, want[key], "unexpected route %s", key)
		delete(want, key)
		_, declared := g.apiKeyAuthorizer.Lookup(route.Method, route.Path)
		require.False(t, declared, "%s is declared for API keys", key)
	}
	require.Empty(t, want, "every mastery path route is registered")

	// A build without the mastery service registers nothing, and quietly.
	none := gin.New()
	RegisterMasteryPathRoutes(none.Group("/api/v1"), nil, g)
	require.Empty(t, none.Routes())
}
