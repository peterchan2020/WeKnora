package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/types"
)

// A mastery tutor's settings that no model call could be made with are refused
// where an agent is created, as a 400 that names the setting — and never
// reach the store.
func TestCreateAgentRefusesMasterySettingsNoCallCouldBeMadeWith(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(middleware.ErrorHandler())
	// No service: a request that got past validation would fail loudly.
	router.POST("/agents", (&CustomAgentHandler{}).CreateAgent)

	body, err := json.Marshal(map[string]any{
		"name": "Tutor",
		"config": map[string]any{
			"mastery": map[string]any{"judge_model_id": "model-ruler", "judge_max_tokens": 8},
		},
	})
	require.NoError(t, err)
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(7))
	request := httptest.NewRequest(http.MethodPost, "/agents", bytes.NewReader(body)).WithContext(ctx)
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()

	router.ServeHTTP(recorder, request)

	require.Equal(t, http.StatusBadRequest, recorder.Code, recorder.Body.String())
	require.Contains(t, recorder.Body.String(), "judge_max_tokens")
}
