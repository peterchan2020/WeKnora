package service

// The image pipeline's use of the vision probe: a model that reads no image is
// given none.

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/Tencent/WeKnora/internal/models/vlm"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/require"
)

// answersVisionProbe is what a fake that stands for a model that reads images
// answers when it is shown the probe image, and whether a prompt is the
// probe's. A fake answers it before it records the call, so the probe is not
// counted among the calls a test pins.
func answersVisionProbe(prompt string) (string, bool) {
	return vlm.VisionProbeText, prompt == vlm.VisionProbePrompt
}

// probeVLM is a vision model that answers as told: what it says of the probe
// image, one reply per probe, and what it says of anything else.
type probeVLM struct {
	id string
	// replies is what it answers the probe image; left empty, it reads it.
	replies []string
	// probeErr fails the probe, and only the probe.
	probeErr error
	other    func(prompt string) (string, error)

	probes, others int
}

func (p *probeVLM) Predict(ctx context.Context, images [][]byte, prompt string) (string, error) {
	return p.PredictWithOptions(ctx, images, prompt, nil)
}

func (p *probeVLM) PredictWithOptions(
	_ context.Context, _ [][]byte, prompt string, _ *vlm.PredictOptions,
) (string, error) {
	if _, probed := answersVisionProbe(prompt); probed {
		p.probes++
		if p.probeErr != nil {
			return "", p.probeErr
		}
		if len(p.replies) == 0 {
			return vlm.VisionProbeText, nil
		}
		return p.replies[min(p.probes-1, len(p.replies)-1)], nil
	}
	p.others++
	if p.other == nil {
		return "", fmt.Errorf("asked something other than the probe: %q", prompt)
	}
	return p.other(prompt)
}

func (p *probeVLM) GetModelName() string { return "the model under test" }
func (p *probeVLM) GetModelID() string   { return p.id }

var _ vlm.VLM = (*probeVLM)(nil)

// A model that does not read images is given no image: the task ends with a
// permanent error that names the model, nothing of the image is written, and
// the image's span says why.
func TestProcessImageRefusesAModelThatDoesNotReadImages(t *testing.T) {
	vlm.ResetVisionVerdictsForTest()
	repo := &attrsChunkRepo{}
	svc := newAttrsTestService(&attrsFileService{body: testPNG(t)}, repo)
	blind := &probeVLM{id: "blind-in-process", replies: []string{"A red circle on a white background."}}
	tracker := &ocrTestTracker{failed: map[string]string{}, outputs: map[string]types.JSONMap{}}
	out := types.JSONMap{}

	err := svc.processImage(context.Background(), &types.ImageMultimodalPayload{
		ImageURL: "local://test.png", Attempt: 1,
	}, blind, types.VLMConfig{}, tracker, out)

	require.ErrorIs(t, err, vlm.ErrReadsNoImages)
	require.ErrorIs(t, err, asynq.SkipRetry, "the same model answers the same way to every image")
	require.ErrorContains(t, err, "blind-in-process")
	require.ErrorContains(t, err, "does not read images")
	require.Equal(t, outcomeFailed, out[keyOutcome])
	require.Empty(t, repo.created, "something was written for a model that reads no image")
	require.Equal(t, 1, blind.probes, "a model that did not read is not asked again")
	require.Zero(t, blind.others, "the image itself was read by a model that reads no image")
	require.Equal(t, "MULTIMODAL_VLM_READS_NO_IMAGES", tracker.failed["multimodal.image[0]"])
}

// A model that reads images is asked once — it has to read twice to be
// believed — however many images it is given, and every one of them is read.
func TestProcessImageProbesAModelThatReadsImagesOnce(t *testing.T) {
	vlm.ResetVisionVerdictsForTest()
	repo := &attrsChunkRepo{}
	svc := newAttrsTestService(&attrsFileService{body: testPNG(t)}, repo)
	model := &probeVLM{
		id: "reads-in-process",
		other: func(string) (string, error) {
			return "contain.text: block\nDESCRIPTION: a stubbed image\n", nil
		},
	}
	tracker := &ocrTestTracker{failed: map[string]string{}, outputs: map[string]types.JSONMap{}}
	for range 3 {
		out := types.JSONMap{}
		err := svc.processImage(context.Background(), &types.ImageMultimodalPayload{
			ImageURL: "local://test.png",
		}, model, types.VLMConfig{}, tracker, out)
		require.NoError(t, err)
	}
	require.Equal(t, 2, model.probes, "the model was asked again for every image")
	require.NotEmpty(t, model.others, "every image was read")
	require.NotEmpty(t, repo.created)
}

// A model that could not be asked is not judged: the task fails to be retried,
// and nothing says the model does not read images.
func TestProcessImageRetriesWhenTheProbeItselfFails(t *testing.T) {
	vlm.ResetVisionVerdictsForTest()
	repo := &attrsChunkRepo{}
	svc := newAttrsTestService(&attrsFileService{body: testPNG(t)}, repo)
	down := &probeVLM{id: "down-in-process", probeErr: errors.New("the provider is down")}
	out := types.JSONMap{}

	err := svc.processImage(context.Background(), &types.ImageMultimodalPayload{
		ImageURL: "local://test.png",
	}, down, types.VLMConfig{}, &ocrTestTracker{failed: map[string]string{}, outputs: map[string]types.JSONMap{}}, out)

	require.ErrorContains(t, err, "the provider is down")
	require.False(t, errors.Is(err, vlm.ErrReadsNoImages), "a failing probe is not a verdict")
	require.False(t, errors.Is(err, asynq.SkipRetry), "the model may answer when it is asked again")
	require.Empty(t, repo.created)
}
