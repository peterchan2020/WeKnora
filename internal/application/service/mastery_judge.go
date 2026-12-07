package service

// The tutor's judge: the chat model that rules on what the exact grader
// cannot settle, and the two assessments that go through it.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/Tencent/WeKnora/internal/mastery"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

var (
	// ErrMasteryNoJudgeModel is a workspace with no chat model to judge with.
	ErrMasteryNoJudgeModel = errors.New("no chat model is available to assess answers")
	// errMasteryJudgeReply is a model that was asked twice and carried no JSON
	// object either time.
	errMasteryJudgeReply = errors.New("the assessing model returned no JSON object")
)

const (
	// masteryJudgePurpose names the call where model usage is recorded.
	masteryJudgePurpose = "mastery_judge"
	// masteryJudgeTokens bounds one judge reply.
	masteryJudgeTokens = 8192
	// masteryJudgeTemperature keeps a verdict on the same answer stable.
	masteryJudgeTemperature = 0.1
)

// GradeSemantic grades the path's open question, or the one params names.
// What the exact grader cannot settle goes to the judge, outside the unit of
// work, and is committed under the fence. modelID is the chat model that
// judges; empty is the workspace's utility model.
func (s *masteryService) GradeSemantic(ctx context.Context, tenantID uint64, pathID string,
	params mastery.GradeInteractionParams, modelID string,
) (*mastery.Interaction, bool, error) {
	if params.Scheduler == nil {
		params.Scheduler = mastery.NewScheduler()
	}
	store := pathStore{ctx: ctx, paths: s.paths, tenantID: tenantID, pathID: pathID}
	return mastery.GradeInteractionSemantic(ctx, store, params, s.judge(modelID))
}

// AssessQualitative is the qualitative gate on one objective: the learner's
// explanation goes to the judge, and a final verdict is recorded.
func (s *masteryService) AssessQualitative(ctx context.Context, tenantID uint64, pathID string,
	params mastery.AssessQualitativeParams, modelID string,
) (map[string]any, error) {
	if params.Scheduler == nil {
		params.Scheduler = mastery.NewScheduler()
	}
	store := pathStore{ctx: ctx, paths: s.paths, tenantID: tenantID, pathID: pathID}
	return mastery.AssessQualitativeSemantic(ctx, store, params, s.judge(modelID))
}

// pathStore is one path's storage as the semantic pipelines see it.
type pathStore struct {
	ctx      context.Context
	paths    interfaces.MasteryPathRepository
	tenantID uint64
	pathID   string
}

func (p pathStore) Mutate(fn func(tx mastery.InteractionTx) error) error {
	return p.paths.Mutate(p.ctx, p.tenantID, p.pathID, func(tx interfaces.MasteryPathTx) error {
		return fn(tx)
	})
}

// judge is the judge over one chat model, found when it is first needed: an
// answer the exact grader settles never reaches a model.
func (s *masteryService) judge(modelID string) mastery.Judge {
	var request mastery.JudgeRequest
	var err error
	return func(ctx context.Context, items []mastery.JudgeItem) (map[string]*mastery.Verdict, error) {
		if request == nil && err == nil {
			var model chat.Chat
			if model, err = s.judgeModel(ctx, modelID); err == nil {
				request = func(ctx context.Context, instruction string, payload any) (any, error) {
					return askJSON(ctx, model, instruction, payload)
				}
			}
		}
		if err != nil {
			return nil, err
		}
		return mastery.JudgeAnswers(ctx, request, items)
	}
}

// judgeModel is the chat model that judges: the one named, else the
// workspace's utility model.
func (s *masteryService) judgeModel(ctx context.Context, modelID string) (chat.Chat, error) {
	if strings.TrimSpace(modelID) == "" {
		models, err := s.models.ListModels(ctx)
		if err != nil {
			return nil, err
		}
		if utility := types.PickUtilityModel(models); utility != nil {
			modelID = utility.ID
		}
	}
	if strings.TrimSpace(modelID) == "" {
		return nil, ErrMasteryNoJudgeModel
	}
	return s.models.GetChatModel(ctx, modelID)
}

// askJSON requests one JSON object from the model: the instruction as its
// system message, the payload as JSON for its user message. A reply that
// carries no JSON object is asked for again with reasoning turned off, as a
// reasoning model may spend its budget before the answer.
func askJSON(ctx context.Context, model chat.Chat, instruction string, payload any) (any, error) {
	encoded, err := encodePayload(payload)
	if err != nil {
		return nil, err
	}
	messages := []chat.Message{
		{Role: "system", Content: instruction},
		{Role: "user", Content: encoded},
	}
	for attempt := 0; attempt < 2; attempt++ {
		options := &chat.ChatOptions{
			Temperature: masteryJudgeTemperature, MaxTokens: masteryJudgeTokens,
		}
		if attempt > 0 {
			off := false
			options.Thinking = &off
		}
		reply, err := model.Chat(types.WithLLMCallMetadata(ctx, masteryJudgePurpose, ""), messages, options)
		if err != nil {
			return nil, err
		}
		if value, ok := mastery.FirstJSONValue(reply.Content); ok {
			if _, isObject := value.(*mastery.OrderedObject); isObject {
				return value, nil
			}
		}
	}
	return nil, errMasteryJudgeReply
}

// encodePayload is the payload as the judge is shown it: JSON with its
// characters as they are, not escaped.
func encodePayload(payload any) (string, error) {
	var text bytes.Buffer
	encoder := json.NewEncoder(&text)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(payload); err != nil {
		return "", err
	}
	return text.String(), nil
}
