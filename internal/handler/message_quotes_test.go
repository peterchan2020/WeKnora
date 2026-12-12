package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/types"
)

// A conversation's stored replies reach the service that gives their quotes
// their sources before they are sent — on the newest page and on one asked
// for by time alike. With no such service they are sent as they are stored.
func TestLoadMessagesHandsTheRepliesToTheQuoteCiter(t *testing.T) {
	load := func(citer func(context.Context, []*types.Message), url string) []string {
		gin.SetMode(gin.TestMode)
		router := gin.New()
		router.Use(middleware.ErrorHandler())
		reply := func() []*types.Message {
			return []*types.Message{{
				ID: "a1", Role: "assistant", AgentID: types.BuiltinMasteryTutorID,
				Content: "> a quoted passage", IsCompleted: true,
			}}
		}
		router.GET("/messages/:session_id/load", (&MessageHandler{
			MessageService: &stubMessageService{
				getRecent: func(context.Context, string, int) ([]*types.Message, error) {
					return reply(), nil
				},
				getBeforeTime: func(context.Context, string, time.Time, int) ([]*types.Message, error) {
					return reply(), nil
				},
			},
			QuoteCiter: citer,
		}).LoadMessages)

		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, url, nil))
		require.Equal(t, http.StatusOK, recorder.Code, url)
		var response struct {
			Data []types.Message `json:"data"`
		}
		require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &response))
		require.Len(t, response.Data, 1)
		return []string{response.Data[0].Content}
	}

	for _, url := range []string{"/messages/s1/load", "/messages/s1/load?before_time=2026-09-18T09:00:00Z"} {
		require.Equal(t, []string{"> a quoted passage <kb/>"}, load(func(_ context.Context, messages []*types.Message) {
			for _, message := range messages {
				message.Content += " <kb/>"
			}
		}, url), url)
		require.Equal(t, []string{"> a quoted passage"}, load(nil, url), url)
	}
}
