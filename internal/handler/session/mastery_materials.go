package session

// What a turn offers a learning route: a run that can design one reads the
// turn's uploads in full, here, before the tutor starts.

import (
	"fmt"
	"slices"
	"strings"
	"time"

	agenttools "github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
)

// canDesignMasteryRoute reports whether the agent of a turn can design a
// learning route, which is read off the turn's uploads.
func canDesignMasteryRoute(agent *types.CustomAgent) bool {
	return agent != nil && slices.Contains(
		agenttools.EffectiveAllowedTools(agent.Config.AllowedTools), agenttools.ToolMasteryDesignPath)
}

// collectMasteryUploads is what the turn uploaded, for a learning route to be
// designed off: the files sent along, read in whole, and what a vision model
// said of the images. An agent reads a file through the passages it picks; a
// route is read off the whole of a document, so the files are read here in
// full, waiting — with the timeline step the other modes show — for one that
// is still being parsed. What the turn named with @ joins it where the turn's
// scope is resolved. Nothing is collected for a run that cannot design a route.
func (h *Handler) collectMasteryUploads(streamCtx *sseStreamContext, reqCtx *qaRequestContext) {
	if !canDesignMasteryRoute(reqCtx.customAgent) {
		return
	}
	ctx := streamCtx.asyncCtx
	materials := &types.MasteryMaterials{}

	// Legacy inline uploads carry their content; stored documents are read below.
	for _, att := range reqCtx.attachments {
		if att.ID == "" && strings.TrimSpace(att.Content) != "" {
			materials.Attachments = append(materials.Attachments,
				types.MasteryText{Name: att.FileName, Content: att.Content})
		}
	}
	tenantID, sessionID := reqCtx.session.TenantID, reqCtx.sessionID
	if len(reqCtx.attachmentIDs) > 0 {
		h.awaitMasteryAttachments(streamCtx, reqCtx)
		for _, id := range reqCtx.attachmentIDs {
			document, err := h.temporaryDocuments.Get(ctx, tenantID, sessionID, id)
			if err != nil || document == nil || document.Status != types.TemporaryDocumentStatusReady {
				// One that failed or is still parsing is left out: the learner
				// is told how many, by the step above.
				continue
			}
			materials.Attachments = append(materials.Attachments,
				types.MasteryText{Name: document.FileName, Content: document.Content})
		}
	}

	language := types.LanguageFromContextOrDefault(ctx)
	for i, image := range reqCtx.images {
		address := image.Data
		if address == "" {
			address = image.URL
		}
		if address == "" {
			continue
		}
		materials.Images = append(materials.Images, types.MasteryImage{
			Name:    masteryImageName(i, len(reqCtx.images), language),
			Content: strings.TrimSpace(image.Caption),
			URL:     address,
		})
	}
	if materials.Empty() {
		return
	}
	reqCtx.masteryMaterials = materials
	logger.Infof(ctx, "[Mastery] the turn offers a route %d file(s) and %d image(s)",
		len(materials.Attachments), len(materials.Images))
}

// awaitMasteryAttachments waits, with a timeline step, for the turn's documents
// that are still being parsed, the way a non-agent turn does.
func (h *Handler) awaitMasteryAttachments(streamCtx *sseStreamContext, reqCtx *qaRequestContext) {
	ctx := streamCtx.asyncCtx
	tenantID, sessionID := reqCtx.session.TenantID, reqCtx.sessionID
	if !h.hasPendingAttachments(ctx, tenantID, sessionID, reqCtx.attachmentIDs) {
		return
	}
	toolCallID := uuid.NewString()
	start := time.Now()
	_ = streamCtx.eventBus.Emit(ctx, event.Event{
		Type:      event.EventAgentToolCall,
		SessionID: sessionID,
		Data: event.AgentToolCallData{
			ToolCallID: toolCallID,
			ToolName:   "attachment_parsing",
			Iteration:  0,
		},
	})
	waitTimeout := attachmentParseWaitTimeout()
	if reqCtx.customAgent != nil && reqCtx.customAgent.Config.AttachmentParseWaitTimeoutSec > 0 {
		waitTimeout = time.Duration(reqCtx.customAgent.Config.AttachmentParseWaitTimeoutSec) * time.Second
	}
	h.waitForAttachments(ctx, tenantID, sessionID, reqCtx.attachmentIDs, waitTimeout)
	ready, skipped := h.partitionReadyAttachments(ctx, tenantID, sessionID, reqCtx.attachmentIDs)
	output := fmt.Sprintf("已解析 %d 个附件", len(ready))
	if skipped > 0 {
		output += fmt.Sprintf("，%d 个未完成已跳过", skipped)
	}
	_ = streamCtx.eventBus.Emit(ctx, event.Event{
		Type:      event.EventAgentToolResult,
		SessionID: sessionID,
		Data: event.AgentToolResultData{
			ToolCallID: toolCallID,
			ToolName:   "attachment_parsing",
			Output:     output,
			Success:    true,
			Duration:   time.Since(start).Milliseconds(),
			Iteration:  0,
			Data: map[string]interface{}{
				"display_type":  "attachment_parsing",
				"parsed_count":  len(ready),
				"skipped_count": skipped,
			},
		},
	})
}

// masteryImageName is what an image the learner sent is called on a route's
// card, where it has no file name of its own: numbered only beside another.
func masteryImageName(index, total int, language string) string {
	if strings.HasPrefix(strings.ToLower(language), "zh") {
		if total == 1 {
			return "图片"
		}
		return fmt.Sprintf("图片 %d", index+1)
	}
	if total == 1 {
		return "Image"
	}
	return fmt.Sprintf("Image %d", index+1)
}
