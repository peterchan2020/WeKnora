package handler

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

// GetLearningGraph godoc
// @Summary      Read the learning graph of a wiki
// @Description  Return the learning graph a mastery route is cut from: the state it is in — and, while a build is running, how far it has got — with, once built, the pages that can be learned, the layer each stands in, what each teaches, and the relations between them. The graph is built when a document is added to the knowledge base or parsed again; it is not built on request.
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

// GetLearningGraphStatus godoc
// @Summary      Read how the learning graph of a wiki stands
// @Description  Return the state of the learning graph — and, while a build is running, how far it has got — with none of its pages: what a page that watches a build reads again and again.
// @Tags         Wiki
// @Produce      json
// @Param        kb_id  path  string  true  "Knowledge base ID"
// @Success      200  {object}  types.WikiLearningGraphStatus
// @Failure      400  {object}  handler.WikiErrorResponse  "Not a Wiki knowledge base, or no access"
// @Failure      500  {object}  handler.WikiErrorResponse
// @Security     Bearer
// @Router       /knowledgebase/{kb_id}/wiki/learning-graph/status [get]
func (h *WikiPageHandler) GetLearningGraphStatus(c *gin.Context) {
	kbID, _, err := h.validateWikiKB(c)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if h.learningGraph == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "the learning graph is not available"})
		return
	}
	status, err := h.learningGraph.Status(c.Request.Context(), kbID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, status)
}
