package handler

import (
	"errors"
	"net/http"

	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
)

// GetLearningGraph godoc
// @Summary      Read the learning graph of a wiki
// @Description  Return the learning graph a mastery route is cut from: the state it is in, and — once built — the pages that can be learned with the layer each stands in, what each teaches, and the relations between them.
// @Tags         Wiki
// @Produce      json
// @Param        kb_id  path  string  true  "Knowledge base ID"  extensions(x-agent=knowledge_base_id)
// @Success      200  {object}  types.WikiLearningGraphResponse
// @Failure      400  {object}  handler.WikiErrorResponse  "Not a Wiki knowledge base, or no access"
// @Failure      500  {object}  handler.WikiErrorResponse
// @Security     Bearer
// @x-agent      {"id":"wiki.learning_graph","risk":"read","root":"pages"}
// @x-agent-hint "state is none, building, ready, stale, failed or disabled. A page's layer is how many generations of prerequisites stand before it; a requires relation reads source needs target first."
// @Router       /knowledgebase/{kb_id}/wiki/learning-graph [get]
func (h *WikiPageHandler) GetLearningGraph(c *gin.Context) {
	kbID, _, err := h.validateWikiKB(c)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if h.learningGraph == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "the learning graph is not available"})
		return
	}
	graph, err := h.learningGraph.Describe(c.Request.Context(), kbID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, graph)
}

// RebuildLearningGraph godoc
// @Summary      Rebuild the learning graph of a wiki
// @Description  Schedule a build of the learning graph: what each page teaches is read onto the page, and the relations between pages that say which has to be learned first are labelled again. A graph already built from the pages as they stand is left as it is; a knowledge base that switched its learning graph off is refused.
// @Tags         Wiki
// @Produce      json
// @Param        kb_id  path  string  true  "Knowledge base ID"  extensions(x-agent=knowledge_base_id)
// @Success      202  {object}  handler.WikiMessageResponse
// @Failure      400  {object}  handler.WikiErrorResponse  "Not a Wiki knowledge base, no access, or the learning graph is off"
// @Failure      500  {object}  handler.WikiErrorResponse
// @Security     Bearer
// @x-agent      {"id":"wiki.rebuild_learning_graph","risk":"write","root":"message"}
// @Router       /knowledgebase/{kb_id}/wiki/learning-graph/rebuild [post]
func (h *WikiPageHandler) RebuildLearningGraph(c *gin.Context) {
	kbID, _, err := h.validateWikiKB(c)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if h.learningGraph == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "the learning graph is not available"})
		return
	}
	if err := h.learningGraph.Rebuild(c.Request.Context(), kbID); err != nil {
		// A base that switched its graph off is a request that cannot be met,
		// not a server failure: say so the way the other wiki refusals do.
		if errors.Is(err, interfaces.ErrWikiLearningGraphOff) {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusAccepted, gin.H{
		"success": true,
		"message": "The learning graph will be rebuilt in the background",
	})
}
