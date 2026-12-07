package router

import (
	"github.com/gin-gonic/gin"

	"github.com/Tencent/WeKnora/internal/handler"
)

// RegisterMasteryPathRoutes wires a learner's mastery paths: building one
// from a knowledge base, confirming it, opening a chat on it and detaching
// that chat.
//
// Authorization: the handler always derives (user_id, tenant_id) from the
// auth context, and a path is only ever its builder's — so a Viewer floor is
// the right gate, the same as the per-user favorites. Building a path spends
// model calls on the workspace's own knowledge base; nothing here crosses a
// tenant, and no scoped API key is declared for it (default-deny).
func RegisterMasteryPathRoutes(r *gin.RouterGroup, h *handler.MasteryPathHandler, g *rbacGuards) {
	if h == nil {
		return
	}
	paths := r.Group("/mastery/paths")
	{
		// Build a draft with its outline — Viewer+
		paths.POST("/draft", g.Viewer(), h.DraftMasteryPath)
		// List my paths with their outlines — Viewer+
		paths.GET("", g.Viewer(), h.ListMasteryPaths)
		// Read one of my paths — Viewer+
		paths.GET("/:id", g.Viewer(), h.GetMasteryPath)
		// Confirm a draft — Viewer+
		paths.POST("/:id/activate", g.Viewer(), h.ActivateMasteryPath)
		// Open a chat that studies the path — Viewer+
		paths.POST("/:id/sessions", g.Viewer(), h.StartMasterySession)
		// Detach a chat from the path — Viewer+
		paths.DELETE("/:id/sessions/:session_id", g.Viewer(), h.DetachMasterySession)
	}
}
