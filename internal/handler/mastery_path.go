package handler

import (
	stderrors "errors"
	"net/http"

	"github.com/Tencent/WeKnora/internal/application/service"
	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
)

// MasteryPathHandler exposes the mastery paths API: a learner's routes
// through material they bound, and the chat sessions that study them.
//
// Authorization model: a path belongs to the user who built it, in the
// workspace they built it in, and both come from the auth middleware.
// Callers never pass a user id: whoever else asks for a path is told it
// does not exist.
type MasteryPathHandler struct {
	service interfaces.MasteryService
}

func NewMasteryPathHandler(masteryService interfaces.MasteryService) *MasteryPathHandler {
	return &MasteryPathHandler{service: masteryService}
}

// DraftMasteryPathRequest is the body for POST /mastery/paths/draft.
type DraftMasteryPathRequest struct {
	KnowledgeBaseID string `json:"knowledge_base_id"`
	Goal            string `json:"goal"`
	Name            string `json:"name"`
	// MustCover names documents a previous route left out, for this one to
	// give a region to: that route's coverage. Forty are named at most.
	MustCover []string `json:"must_cover"`
}

// masteryPathContext is the (userID, tenantID) every path is scoped to.
func masteryPathContext(c *gin.Context) (string, uint64, bool) {
	value, _ := c.Get(types.UserIDContextKey.String())
	userID, _ := value.(string)
	if userID == "" {
		c.Error(apperrors.NewUnauthorizedError("user ID not found"))
		return "", 0, false
	}
	tenantID := c.GetUint64(types.TenantIDContextKey.String())
	if tenantID == 0 {
		c.Error(apperrors.NewUnauthorizedError("workspace ID not found"))
		return "", 0, false
	}
	return userID, tenantID, true
}

// masteryPathRefused answers a request the service refused with the status
// the refusal is. A route the model never designed is reported without the
// model's own words: they are for the log.
func masteryPathRefused(c *gin.Context, err error) {
	switch {
	case stderrors.Is(err, service.ErrMasteryGoalRequired),
		stderrors.Is(err, service.ErrMasteryKnowledgeBaseRequired),
		stderrors.Is(err, service.ErrMasteryPathNoOutline),
		stderrors.Is(err, interfaces.ErrMasterySourcesRequired),
		stderrors.Is(err, interfaces.ErrMasterySourcesUnreadable):
		c.Error(apperrors.NewBadRequestError(err.Error()))
	case stderrors.Is(err, service.ErrMasteryPathNotFound),
		stderrors.Is(err, interfaces.ErrMasterySourceNotFound):
		c.Error(apperrors.NewNotFoundError(err.Error()))
	case stderrors.Is(err, service.ErrMasteryPathNotActive),
		stderrors.Is(err, service.ErrMasteryPathNotDraft),
		stderrors.Is(err, interfaces.ErrMasteryPathRevision):
		c.Error(apperrors.NewConflictError(err.Error()))
	case stderrors.Is(err, interfaces.ErrMasteryNoOutlineModel):
		c.Error(apperrors.NewServiceUnavailableError(err.Error()))
	case stderrors.Is(err, interfaces.ErrMasteryOutlineUnavailable):
		// The model's own words are for the log; the caller is told that no
		// route could be designed.
		logger.ErrorWithFields(c.Request.Context(), err, nil)
		_ = c.Error(apperrors.NewServiceUnavailableError(interfaces.ErrMasteryOutlineUnavailable.Error()))
	default:
		logger.ErrorWithFields(c.Request.Context(), err, nil)
		c.Error(apperrors.NewInternalServerError(err.Error()))
	}
}

// DraftMasteryPath godoc
// @Summary      Build a mastery path
// @Description  Designs a learning route around the goal from what the knowledge base holds — its concept pages, its documents and its passages on the goal — and returns the draft with that route as its outline, with which documents the route left out (coverage), the regions that could not be used, and the material that could not be read. The route is written in the request's language. must_cover names documents a previous route left out, for this one to give a region to.
// @Tags         Mastery
// @Accept       json
// @Produce      json
// @Param        body  body      DraftMasteryPathRequest  true  "Knowledge base and goal"
// @Success      201   {object}  handler.DataResponse{data=types.MasteryPathDesign}
// @Failure      400  {object}  errors.AppError
// @Failure      404  {object}  errors.AppError
// @Failure      503  {object}  errors.AppError
// @Router       /mastery/paths/draft [post]
func (h *MasteryPathHandler) DraftMasteryPath(c *gin.Context) {
	ctx := c.Request.Context()
	userID, tenantID, ok := masteryPathContext(c)
	if !ok {
		return
	}
	var req DraftMasteryPathRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.Error(apperrors.NewBadRequestError("invalid request body").WithDetails(err.Error()))
		return
	}
	design, err := h.service.DraftPath(ctx, tenantID, userID, req.KnowledgeBaseID, req.Name, req.Goal,
		types.MasteryCoverDocuments(req.MustCover))
	if err != nil {
		masteryPathRefused(c, err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{"success": true, "data": design})
}

// ListMasteryPaths godoc
// @Summary      List my mastery paths
// @Description  Lists the caller's mastery paths with their outlines, newest first
// @Tags         Mastery
// @Produce      json
// @Success      200  {object}  handler.DataResponse{data=[]types.MasteryPathView}
// @Router       /mastery/paths [get]
func (h *MasteryPathHandler) ListMasteryPaths(c *gin.Context) {
	ctx := c.Request.Context()
	userID, tenantID, ok := masteryPathContext(c)
	if !ok {
		return
	}
	paths, err := h.service.DescribePaths(ctx, tenantID, userID)
	if err != nil {
		masteryPathRefused(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": paths})
}

// GetMasteryPath godoc
// @Summary      Get a mastery path
// @Description  Reads one of the caller's mastery paths with its outline
// @Tags         Mastery
// @Produce      json
// @Param        id  path      string  true  "Path id"
// @Success      200  {object}  handler.DataResponse{data=types.MasteryPathView}
// @Failure      404  {object}  errors.AppError
// @Router       /mastery/paths/{id} [get]
func (h *MasteryPathHandler) GetMasteryPath(c *gin.Context) {
	ctx := c.Request.Context()
	userID, tenantID, ok := masteryPathContext(c)
	if !ok {
		return
	}
	path, err := h.service.DescribePath(ctx, tenantID, userID, c.Param("id"))
	if err != nil {
		masteryPathRefused(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": path})
}

// ActivateMasteryPath godoc
// @Summary      Confirm a mastery path
// @Description  Makes a drafted path studiable. A path with no outline cannot be studied.
// @Tags         Mastery
// @Produce      json
// @Param        id  path      string  true  "Path id"
// @Success      200  {object}  handler.DataResponse{data=types.MasteryPathView}
// @Failure      400  {object}  errors.AppError
// @Failure      404  {object}  errors.AppError
// @Router       /mastery/paths/{id}/activate [post]
func (h *MasteryPathHandler) ActivateMasteryPath(c *gin.Context) {
	ctx := c.Request.Context()
	userID, tenantID, ok := masteryPathContext(c)
	if !ok {
		return
	}
	pathID := c.Param("id")
	if _, err := h.service.ActivatePath(ctx, tenantID, userID, pathID); err != nil {
		masteryPathRefused(c, err)
		return
	}
	path, err := h.service.DescribePath(ctx, tenantID, userID, pathID)
	if err != nil {
		masteryPathRefused(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": path})
}

// StartMasterySession godoc
// @Summary      Open a chat on a mastery path
// @Description  Opens a chat session that studies an active path — the mastery tutor and the path's knowledge base selected — and binds it to the path
// @Tags         Mastery
// @Produce      json
// @Param        id  path      string  true  "Path id"
// @Success      201  {object}  handler.DataResponse{data=types.Session}
// @Failure      404  {object}  errors.AppError
// @Failure      409  {object}  errors.AppError
// @Router       /mastery/paths/{id}/sessions [post]
func (h *MasteryPathHandler) StartMasterySession(c *gin.Context) {
	ctx := c.Request.Context()
	userID, tenantID, ok := masteryPathContext(c)
	if !ok {
		return
	}
	session, err := h.service.StartSession(ctx, tenantID, userID, c.Param("id"))
	if err != nil {
		masteryPathRefused(c, err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{"success": true, "data": session})
}

// DetachMasterySession godoc
// @Summary      Detach a chat from a mastery path
// @Description  Detaches a chat session from the path it studied. The session stays, as an ordinary chat.
// @Tags         Mastery
// @Param        id          path      string  true  "Path id"
// @Param        session_id  path      string  true  "Session id"
// @Success      200  {object}  handler.SuccessResponse
// @Failure      404  {object}  errors.AppError
// @Router       /mastery/paths/{id}/sessions/{session_id} [delete]
func (h *MasteryPathHandler) DetachMasterySession(c *gin.Context) {
	ctx := c.Request.Context()
	userID, tenantID, ok := masteryPathContext(c)
	if !ok {
		return
	}
	pathID, sessionID := c.Param("id"), c.Param("session_id")
	// The path is read first: whether a session is on somebody else's path
	// is not the caller's to learn.
	if _, err := h.service.GetPath(ctx, tenantID, userID, pathID); err != nil {
		masteryPathRefused(c, err)
		return
	}
	binding, err := h.service.SessionPath(ctx, tenantID, sessionID)
	if err != nil {
		masteryPathRefused(c, err)
		return
	}
	if binding == nil || binding.PathID != pathID {
		c.Error(apperrors.NewNotFoundError("mastery path session not found"))
		return
	}
	detached, err := h.service.UnbindSession(ctx, tenantID, sessionID)
	if err != nil {
		masteryPathRefused(c, err)
		return
	}
	if !detached {
		c.Error(apperrors.NewNotFoundError("mastery path session not found"))
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}
