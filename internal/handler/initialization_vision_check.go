package handler

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Tencent/WeKnora/internal/models/vlm"
	"github.com/Tencent/WeKnora/internal/types"
)

func (h *InitializationHandler) checkVisionModelConnection(
	ctx context.Context, model *types.Model, appID, appSecret string,
) (bool, string) {
	// Allow local model cold-loading and reasoning VLMs time to finish the probes.
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()

	instance, err := vlm.NewVLM(vlm.ConfigFromModel(model, appID, appSecret), h.ollamaService)
	if err != nil {
		return false, fmt.Sprintf("创建视觉模型实例失败: %v", err)
	}

	// The model is asked to read a picture of known content. A model that takes
	// no image answers a request to describe a picture all the same, in words of
	// its own, so a reply that is merely there says only that the model was
	// reached.
	reads, err := vlm.ProbeReadsImages(ctx, instance)
	if errors.Is(err, vlm.ErrTruncatedCompletion) {
		return false, "视觉模型回复被截断，请检查输出额度或模型配置"
	}
	if err != nil {
		return false, fmt.Sprintf("%s：%v", classifyConnectionError(err.Error()), err)
	}
	if !reads {
		return false, "视觉模型没有读出图片中的文字，请确认它支持图片输入"
	}
	return true, "连接正常，模型可用"
}
