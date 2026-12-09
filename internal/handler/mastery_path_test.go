package handler

// The mastery paths API over a scripted service: what each call is scoped
// to, what comes back, and which refusal is which status.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/service"
	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// masteryPathStub is the mastery service as far as the handler is
// concerned: every call is remembered with what it was asked, answered with
// what the test scripted, or refused through refuse.
type masteryPathStub struct {
	interfaces.MasteryService
	calls []string
	// args holds, per call, the (tenantID, userID, ids...) it was scoped to.
	args   [][]any
	refuse func(call string) error

	design    *types.MasteryPathDesign
	view      *types.MasteryPathView
	session   *types.Session
	binding   *types.MasteryPathSession
	detached  bool
	activated bool
}

func (s *masteryPathStub) asked(call string, args ...any) error {
	s.calls = append(s.calls, call)
	s.args = append(s.args, args)
	if s.refuse != nil {
		return s.refuse(call)
	}
	return nil
}

func (s *masteryPathStub) DraftPath(_ context.Context, tenantID uint64, userID,
	knowledgeBaseID, name, goal string, mustCover []string,
) (*types.MasteryPathDesign, error) {
	if err := s.asked("draft", tenantID, userID, knowledgeBaseID, name, goal, mustCover); err != nil {
		return nil, err
	}
	return s.design, nil
}

func (s *masteryPathStub) DescribePath(_ context.Context, tenantID uint64, userID, pathID string,
) (*types.MasteryPathView, error) {
	if err := s.asked("describe", tenantID, userID, pathID); err != nil {
		return nil, err
	}
	return s.current(), nil
}

// current is the path as the stub holds it: active once it was activated.
func (s *masteryPathStub) current() *types.MasteryPathView {
	if !s.activated {
		return s.view
	}
	activated := *s.view
	activated.Status = types.MasteryPathActive
	return &activated
}

func (s *masteryPathStub) DescribePaths(_ context.Context, tenantID uint64, userID string,
) ([]*types.MasteryPathView, error) {
	if err := s.asked("list", tenantID, userID); err != nil {
		return nil, err
	}
	return []*types.MasteryPathView{s.current()}, nil
}

func (s *masteryPathStub) ActivatePath(_ context.Context, tenantID uint64, userID, pathID string,
) (*types.MasteryPath, error) {
	if err := s.asked("activate", tenantID, userID, pathID); err != nil {
		return nil, err
	}
	s.activated = true
	return &types.MasteryPath{ID: pathID, Status: types.MasteryPathActive}, nil
}

func (s *masteryPathStub) GetPath(_ context.Context, tenantID uint64, userID, pathID string,
) (*types.MasteryPath, error) {
	if err := s.asked("get", tenantID, userID, pathID); err != nil {
		return nil, err
	}
	return &types.MasteryPath{ID: pathID}, nil
}

func (s *masteryPathStub) StartSession(_ context.Context, tenantID uint64, userID, pathID string,
) (*types.Session, error) {
	if err := s.asked("start", tenantID, userID, pathID); err != nil {
		return nil, err
	}
	return s.session, nil
}

func (s *masteryPathStub) SessionPath(_ context.Context, tenantID uint64, sessionID string,
) (*types.MasteryPathSession, error) {
	if err := s.asked("session", tenantID, sessionID); err != nil {
		return nil, err
	}
	return s.binding, nil
}

func (s *masteryPathStub) UnbindSession(_ context.Context, tenantID uint64, sessionID string,
) (bool, error) {
	if err := s.asked("unbind", tenantID, sessionID); err != nil {
		return false, err
	}
	return s.detached, nil
}

// newMasteryPathRouter serves the mastery paths with the identity the auth
// middleware would have set: none, when both are empty.
func newMasteryPathRouter(stub *masteryPathStub, userID string, tenantID uint64) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(middleware.ErrorHandler())
	r.Use(func(c *gin.Context) {
		if userID != "" {
			c.Set(types.UserIDContextKey.String(), userID)
		}
		if tenantID != 0 {
			c.Set(types.TenantIDContextKey.String(), tenantID)
		}
		c.Next()
	})
	h := NewMasteryPathHandler(stub)
	r.POST("/mastery/paths/draft", h.DraftMasteryPath)
	r.GET("/mastery/paths", h.ListMasteryPaths)
	r.GET("/mastery/paths/:id", h.GetMasteryPath)
	r.POST("/mastery/paths/:id/activate", h.ActivateMasteryPath)
	r.POST("/mastery/paths/:id/sessions", h.StartMasterySession)
	r.DELETE("/mastery/paths/:id/sessions/:session_id", h.DetachMasterySession)
	return r
}

// serve makes one call and gives its recorded answer.
func serve(r *gin.Engine, method, path, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		request.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, request)
	return w
}

// dataOf is the "data" of a successful body.
func dataOf(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var body struct {
		Success bool           `json:"success"`
		Data    map[string]any `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body), w.Body.String())
	require.True(t, body.Success, w.Body.String())
	return body.Data
}

// A path is built, confirmed, studied, read and listed — every call scoped
// to the identity the auth middleware set, never to a parameter.
func TestMasteryPathsAreBuiltConfirmedAndStudied(t *testing.T) {
	view := &types.MasteryPathView{
		ID: "path-1", Name: "Vectors", Goal: "Diagonalise a matrix", Status: types.MasteryPathDraft,
		Modules: []types.MasteryModuleView{{
			ID: "path-1_m0", Name: "Vectors", Objective: "Read a vector space",
			KnowledgePoints: []types.MasteryObjectiveView{{ID: "path-1_m0_kp0", Name: "Basis", Type: "memory"}},
		}},
	}
	stub := &masteryPathStub{
		design: &types.MasteryPathDesign{MasteryPathView: view, UnplacedThemes: []string{"Limits"}},
		view:   view,
		session: &types.Session{
			ID: "session-1", Title: "Vectors",
			LastRequestState: &types.SessionLastRequestState{AgentID: types.BuiltinMasteryTutorID},
		},
		binding:  &types.MasteryPathSession{SessionID: "session-1", PathID: "path-1"},
		detached: true,
	}
	r := newMasteryPathRouter(stub, "learner", 7)

	w := serve(r, http.MethodPost, "/mastery/paths/draft",
		`{"knowledge_base_id":"kb-1","goal":"Diagonalise a matrix","name":"Vectors"}`)
	require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
	// The draft is the path's own fields, at the top of "data", beside what
	// the design could not place.
	drafted := dataOf(t, w)
	require.Equal(t, "path-1", drafted["id"])
	require.Equal(t, []any{"Limits"}, drafted["unplaced_themes"])
	require.Equal(t, []any{uint64(7), "learner", "kb-1", "Vectors", "Diagonalise a matrix", []string{}}, stub.args[0])

	w = serve(r, http.MethodPost, "/mastery/paths/path-1/activate", "")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Equal(t, "active", dataOf(t, w)["status"])
	w = serve(r, http.MethodPost, "/mastery/paths/path-1/sessions", "")
	require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
	require.Equal(t, "session-1", dataOf(t, w)["id"])
	w = serve(r, http.MethodGet, "/mastery/paths/path-1", "")
	require.Equal(t, http.StatusOK, w.Code)
	require.Equal(t, "Diagonalise a matrix", dataOf(t, w)["goal"])
	w = serve(r, http.MethodGet, "/mastery/paths", "")
	require.Equal(t, http.StatusOK, w.Code)
	var listed struct {
		Success bool                     `json:"success"`
		Data    []*types.MasteryPathView `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &listed))
	require.Equal(t, []*types.MasteryPathView{stub.current()}, listed.Data, "an activated path is listed as active")
	w = serve(r, http.MethodDelete, "/mastery/paths/path-1/sessions/session-1", "")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())

	// Every call carried the caller's workspace, every call about a path
	// carried the caller as well, and each named the path or the chat.
	require.Equal(t, []string{
		"draft", "activate", "describe", "start", "describe", "list", "get", "session", "unbind",
	}, stub.calls)
	for i, call := range stub.calls {
		args := stub.args[i]
		require.Equal(t, uint64(7), args[0], "%s: tenant %v", call, args)
		if call != "session" && call != "unbind" {
			require.Equal(t, "learner", args[1], "%s: user %v", call, args)
		}
	}
	require.Equal(t, []any{uint64(7), "learner", "path-1"}, stub.args[1], "activation is asked for the path")
	require.Equal(t, []any{uint64(7), "learner", "path-1"}, stub.args[3])
	require.Equal(t, []any{uint64(7), "session-1"}, stub.args[7])
	require.Equal(t, []any{uint64(7), "session-1"}, stub.args[8])

	// An empty draft is "[]", never null. The files a previous route left out
	// are asked for by name, without the blank ones.
	stub.design.UnplacedThemes = []string{}
	w = serve(r, http.MethodPost, "/mastery/paths/draft",
		`{"knowledge_base_id":"kb-1","goal":"g","must_cover":[" Notes.pdf "," "]}`)
	require.Contains(t, w.Body.String(), `"unplaced_themes":[]`)
	require.Equal(t, []string{"Notes.pdf"}, stub.args[9][5], "must_cover reaches the service")
}

// What the service refuses is answered with the status the refusal is — and
// the same status whichever endpoint met it. A route the model never
// designed is reported without the model's own words.
func TestMasteryPathRefusalsAreAnsweredAsStatuses(t *testing.T) {
	for _, tc := range []struct {
		name   string
		refuse error
		status int
	}{
		{"no goal", service.ErrMasteryGoalRequired, http.StatusBadRequest},
		{"no knowledge base", service.ErrMasteryKnowledgeBaseRequired, http.StatusBadRequest},
		{"nothing to study yet", service.ErrMasteryPathNoOutline, http.StatusBadRequest},
		{"nothing bound to design from", interfaces.ErrMasterySourcesRequired, http.StatusBadRequest},
		{"nothing readable in the uploads", interfaces.ErrMasterySourcesUnreadable, http.StatusBadRequest},
		{"a route confirmed that is no draft", service.ErrMasteryPathNotDraft, http.StatusConflict},
		{"someone else's path", service.ErrMasteryPathNotFound, http.StatusNotFound},
		{"a knowledge base that is not there", interfaces.ErrMasterySourceNotFound, http.StatusNotFound},
		{"not active", service.ErrMasteryPathNotActive, http.StatusConflict},
		{"changed under the request", interfaces.ErrMasteryPathRevision, http.StatusConflict},
		{"no model to design with", interfaces.ErrMasteryNoOutlineModel, http.StatusServiceUnavailable},
		{"the model never answered",
			fmt.Errorf("%w: the model endpoint timed out", interfaces.ErrMasteryOutlineUnavailable),
			http.StatusServiceUnavailable},
		{"the store is down", errors.New("database is locked"), http.StatusInternalServerError},
	} {
		stub := &masteryPathStub{}
		stub.refuse = func(string) error { return tc.refuse }
		r := newMasteryPathRouter(stub, "learner", 7)
		for _, call := range []struct{ method, path string }{
			{http.MethodPost, "/mastery/paths/draft"},
			{http.MethodPost, "/mastery/paths/path-1/activate"},
			{http.MethodPost, "/mastery/paths/path-1/sessions"},
			{http.MethodGet, "/mastery/paths/path-1"},
			{http.MethodGet, "/mastery/paths"},
		} {
			w := serve(r, call.method, call.path, `{"knowledge_base_id":"kb-1","goal":"g"}`)
			require.Equalf(t, tc.status, w.Code, "%s: %s %s: %s", tc.name, call.method, call.path, w.Body.String())
			if tc.status == http.StatusServiceUnavailable {
				require.NotContains(t, w.Body.String(), "timed out", "the model's own words stay in the log")
			}
		}
	}
}

// Without the identity the auth middleware sets, nothing is asked of the
// service; neither is a body that does not parse.
func TestMasteryPathsNeedAnIdentityAndABody(t *testing.T) {
	calls := []struct{ method, path string }{
		{http.MethodPost, "/mastery/paths/draft"},
		{http.MethodGet, "/mastery/paths"},
		{http.MethodGet, "/mastery/paths/path-1"},
		{http.MethodPost, "/mastery/paths/path-1/activate"},
		{http.MethodPost, "/mastery/paths/path-1/sessions"},
		{http.MethodDelete, "/mastery/paths/path-1/sessions/session-1"},
	}
	for _, identity := range []struct {
		name   string
		user   string
		tenant uint64
	}{{"no user", "", 7}, {"no workspace", "learner", 0}} {
		stub := &masteryPathStub{}
		r := newMasteryPathRouter(stub, identity.user, identity.tenant)
		for _, call := range calls {
			w := serve(r, call.method, call.path, `{"knowledge_base_id":"kb-1","goal":"g"}`)
			require.Equalf(t, http.StatusUnauthorized, w.Code, "%s: %s %s", identity.name, call.method, call.path)
		}
		require.Empty(t, stub.calls, identity.name)
	}

	stub := &masteryPathStub{}
	r := newMasteryPathRouter(stub, "learner", 7)
	for _, body := range []string{"", "{not json"} {
		w := serve(r, http.MethodPost, "/mastery/paths/draft", body)
		require.Equal(t, http.StatusBadRequest, w.Code, body)
	}
	require.Empty(t, stub.calls, "a body that does not parse never reaches the service")
}

// A chat is detached only from the caller's own path, and only when the
// chat is on that path: another user's path is refused before the chat is
// looked up.
func TestDetachingAChatNeedsTheCallersOwnPath(t *testing.T) {
	stub := &masteryPathStub{
		binding:  &types.MasteryPathSession{SessionID: "s-1", PathID: "path-1"},
		detached: true,
	}
	stub.refuse = func(call string) error {
		if call == "get" {
			return service.ErrMasteryPathNotFound
		}
		return nil
	}
	r := newMasteryPathRouter(stub, "learner", 7)
	w := serve(r, http.MethodDelete, "/mastery/paths/theirs/sessions/s-1", "")
	require.Equal(t, http.StatusNotFound, w.Code)
	require.Equal(t, []string{"get"}, stub.calls, "the chat is not looked up for a path that is not the caller's")

	stub.calls, stub.args, stub.refuse = nil, nil, nil
	for name, path := range map[string]string{
		"a chat on another path": "/mastery/paths/path-2/sessions/s-1",
		"a chat on no path":      "/mastery/paths/path-1/sessions/s-9",
	} {
		stub.binding = &types.MasteryPathSession{SessionID: "s-1", PathID: "path-1"}
		if name == "a chat on no path" {
			stub.binding = nil
		}
		w = serve(r, http.MethodDelete, path, "")
		require.Equal(t, http.StatusNotFound, w.Code, name)
	}
	require.Equal(t, []string{"get", "session", "get", "session"}, stub.calls)

	// Detached between the lookup and the delete: the chat is already off.
	stub.calls = nil
	stub.binding, stub.detached = &types.MasteryPathSession{SessionID: "s-1", PathID: "path-1"}, false
	w = serve(r, http.MethodDelete, "/mastery/paths/path-1/sessions/s-1", "")
	require.Equal(t, http.StatusNotFound, w.Code)
	require.Equal(t, []string{"get", "session", "unbind"}, stub.calls)
}
