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

// masteryJudgeCall is how a ruling is asked of its model as shipped: what an
// agent's own settings are read over (types.MasteryModels.JudgeCall).
var masteryJudgeCall = types.MasteryCall{
	Temperature: masteryJudgeTemperature, MaxTokens: masteryJudgeTokens,
}

// store is one path's storage as the tool pipelines see it.
func (s *masteryService) store(ctx context.Context, tenantID uint64, pathID string) pathStore {
	return pathStore{ctx: ctx, paths: s.paths, tenantID: tenantID, pathID: pathID}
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
// answer the exact grader settles never reaches a model. models names the
// model and how it is asked, as the tutoring agent holds them.
func (s *masteryService) judge(models types.MasteryModels) mastery.Judge {
	request, resolve := s.judgeRequest(models)
	return func(ctx context.Context, items []mastery.JudgeItem) (map[string]*mastery.Verdict, error) {
		if err := resolve(ctx); err != nil {
			return nil, err
		}
		return mastery.JudgeAnswers(ctx, request, items)
	}
}

// reasoningJudge is the judge that rules on whether a right answer showed
// independent understanding (see mastery/verification.go), over the same
// model as judge. An error rules nothing.
func (s *masteryService) reasoningJudge(models types.MasteryModels) mastery.ReasoningJudge {
	request, resolve := s.judgeRequest(models)
	return func(ctx context.Context, item mastery.JudgeItem) (*mastery.ReasoningVerdict, error) {
		if err := resolve(ctx); err != nil {
			return nil, err
		}
		return mastery.JudgeReasoning(ctx, request, item)
	}
}

// judgeRequest is one bounded JSON request to the judge model, and what finds
// that model when it is first needed: a judge looks for its model before it
// rules, so that a workspace with no model to judge with is told so rather
// than handed a ruling that was never made. A model that cannot be found is
// looked for again on the next call, and reports the same error.
func (s *masteryService) judgeRequest(models types.MasteryModels) (mastery.JudgeRequest, func(context.Context) error) {
	var model chat.Chat
	var call types.MasteryCall
	var err error
	resolve := func(ctx context.Context) error {
		if model == nil && err == nil {
			if model, err = s.judgeModel(ctx, models.Judge()); err == nil {
				call = models.JudgeCall(masteryJudgeCall)
			}
		}
		return err
	}
	request := func(ctx context.Context, instruction string, payload any) (any, error) {
		if err := resolve(ctx); err != nil {
			return nil, err
		}
		return askJSON(ctx, model, instruction, payload, call)
	}
	return request, resolve
}

// judgeModel is the chat model that judges or designs: the one named, else —
// for a call made from no conversation — the workspace's utility model.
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
// system message, the payload as JSON for its user message.
func askJSON(ctx context.Context, model chat.Chat, instruction string, payload any, call types.MasteryCall,
) (any, error) {
	encoded, err := encodePayload(payload)
	if err != nil {
		return nil, err
	}
	reply, err := completeJSON(ctx, model, masteryJudgePurpose, call,
		[]chat.Message{
			{Role: "system", Content: instruction},
			{Role: "user", Content: encoded},
		})
	if err != nil {
		return nil, err
	}
	if value, ok := mastery.FirstJSONValue(reply); ok {
		if _, isObject := value.(*mastery.OrderedObject); isObject {
			return value, nil
		}
	}
	return nil, errMasteryJudgeReply
}

// completeJSON is one request for a JSON object, answered with the reply's
// text. A reply that carries no JSON object is asked for again with reasoning
// turned off, as a reasoning model may spend its budget before its answer;
// the second reply is returned as written, for the caller to read or reject.
func completeJSON(ctx context.Context, model chat.Chat, purpose string, call types.MasteryCall,
	messages []chat.Message,
) (string, error) {
	last := ""
	for attempt := 0; attempt < 2; attempt++ {
		options := &chat.ChatOptions{Temperature: call.Temperature, MaxTokens: call.MaxTokens}
		if attempt > 0 {
			off := false
			options.Thinking = &off
		}
		reply, err := model.Chat(types.WithLLMCallMetadata(ctx, purpose, ""), messages, options)
		if err != nil {
			return "", err
		}
		last = reply.Content
		if value, ok := mastery.FirstJSONValue(last); ok {
			if _, isObject := value.(*mastery.OrderedObject); isObject {
				return last, nil
			}
		}
	}
	return last, nil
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
