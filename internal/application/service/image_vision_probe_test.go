package service

// The probe that tells a model that reads images from one that does not: what a
// model is shown, what counts as reading it, what is kept of the answer, and
// what becomes of an image a model that reads none is given.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image/png"
	"sync"
	"testing"

	"github.com/Tencent/WeKnora/internal/models/vlm"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/require"
)

// answersVisionProbe is what a fake model that reads images answers when it is
// shown the probe image, and whether a prompt is the probe's. A fake answers it
// before it records the call, so the probe is not counted among the calls a
// test pins.
func answersVisionProbe(prompt string) (string, bool) {
	return visionProbeText, prompt == visionProbePrompt
}

// probeVLM is a vision model that answers as told: what it says of the probe
// image, what it says of anything else, and what it was shown.
type probeVLM struct {
	id string
	// replies is what it answers the probe image, one per probe.
	replies []string
	// other is what it answers any other prompt.
	other func(prompt string) (string, error)
	// err fails every call, the probe included.
	err error

	probes int
	others int
	shown  [][]byte
}

func (p *probeVLM) Predict(ctx context.Context, images [][]byte, prompt string) (string, error) {
	return p.PredictWithOptions(ctx, images, prompt, nil)
}

func (p *probeVLM) PredictWithOptions(
	_ context.Context, images [][]byte, prompt string, options *vlm.PredictOptions,
) (string, error) {
	p.shown = append(p.shown, images...)
	if prompt == visionProbePrompt {
		p.probes++
	} else {
		p.others++
	}
	if p.err != nil {
		return "", p.err
	}
	if prompt != visionProbePrompt {
		if p.other == nil {
			return "", fmt.Errorf("asked something other than the probe: %q", prompt)
		}
		return p.other(prompt)
	}
	if len(images) != 1 || len(images[0]) == 0 {
		return "", fmt.Errorf("shown %d images", len(images))
	}
	// The probe is asked as the pipeline's first call is: thinking off.
	if options == nil || options.Thinking == nil || *options.Thinking {
		return "", errors.New("the probe was asked with thinking on")
	}
	return p.replies[min(p.probes-1, len(p.replies)-1)], nil
}

func (p *probeVLM) GetModelName() string { return "the model under test" }
func (p *probeVLM) GetModelID() string   { return p.id }

var _ vlm.VLM = (*probeVLM)(nil)

// forgetVisionVerdicts drops what was kept of earlier probes, so that each
// test starts from nothing known of any model.
func forgetVisionVerdicts() { visionVerdicts = sync.Map{} }

// The probe image is a picture any model that reads images can make out: black
// digits on white, large enough to read at a glance, and valid PNG.
func TestVisionProbeImageShowsDigits(t *testing.T) {
	probe, err := visionProbeImage()
	require.NoError(t, err)
	decoded, err := png.Decode(bytes.NewReader(probe))
	require.NoError(t, err)
	require.Equal(t, 352, decoded.Bounds().Dx())
	require.Equal(t, 144, decoded.Bounds().Dy())
	// Black on white: both the ink and the paper are there.
	ink, paper := 0, 0
	for y := decoded.Bounds().Min.Y; y < decoded.Bounds().Max.Y; y++ {
		for x := decoded.Bounds().Min.X; x < decoded.Bounds().Max.X; x++ {
			r, g, b, _ := decoded.At(x, y).RGBA()
			switch {
			case r < 0x2000 && g < 0x2000 && b < 0x2000:
				ink++
			case r > 0xf000 && g > 0xf000 && b > 0xf000:
				paper++
			}
		}
	}
	require.Greater(t, ink, 500, "the digits are not drawn")
	require.Greater(t, paper, 5000, "the digits are not drawn on white")
	// The same picture is had for every probe.
	again, err := visionProbeImage()
	require.NoError(t, err)
	require.Equal(t, probe, again)
}

// A model that names the digits every time reads images; one that describes
// something else does not, and is not asked again. What a model answered is
// kept for a while, so a knowledge base's images do not each ask.
func TestModelReadsImages(t *testing.T) {
	forgetVisionVerdicts()
	ctx := context.Background()

	reads := &probeVLM{id: "reads", replies: []string{"7491", "The text is 7 4 9 1."}}
	ok, err := modelReadsImages(ctx, reads)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, visionProbeTrials, reads.probes, "a model that reads is asked until it has read twice")

	// The verdict is kept: nothing more is asked of the model.
	ok, err = modelReadsImages(ctx, reads)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, visionProbeTrials, reads.probes, "what the model answered was asked again")

	blind := &probeVLM{id: "blind", replies: []string{"A red circle on a white background."}}
	ok, err = modelReadsImages(ctx, blind)
	require.NoError(t, err)
	require.False(t, ok)
	require.Equal(t, 1, blind.probes, "a model that did not read is asked again")
	require.Len(t, blind.shown, 1, "the model was shown no picture")

	// One answer that reads is not enough: a model has to read it every time.
	guess := &probeVLM{id: "guess", replies: []string{"7491", "a blue square"}}
	ok, err = modelReadsImages(ctx, guess)
	require.NoError(t, err)
	require.False(t, ok)

	// A model with no id is known by its name.
	named := &probeVLM{id: "", replies: []string{"7491", "7491"}}
	ok, err = modelReadsImages(ctx, named)
	require.NoError(t, err)
	require.True(t, ok)
}

// A model that could not be asked says nothing of whether it reads images: the
// error is the caller's to retry, and nothing is kept of it.
func TestModelReadsImagesLeavesAFailedProbeUndecided(t *testing.T) {
	forgetVisionVerdicts()
	ctx := context.Background()
	down := &probeVLM{id: "down", err: errors.New("the provider is down")}
	ok, err := modelReadsImages(ctx, down)
	require.ErrorContains(t, err, "the provider is down")
	require.False(t, ok)
	require.Equal(t, 1, down.probes)

	// Nothing was kept: the model is asked again, and answered.
	down.err = nil
	down.replies = []string{"7491", "7491"}
	ok, err = modelReadsImages(ctx, down)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, 3, down.probes)
}

// A reply counts as reading the probe image when it names the digits, whatever
// language it answers in and however it spaces or punctuates them.
func TestReadsProbeText(t *testing.T) {
	for _, reply := range []string{
		"7491",
		"The text is 7491.",
		"7 4 9 1",
		"74 91",
		"图片中的文字是：7491。",
		"Текст на изображении: 7491",
	} {
		require.True(t, readsProbeText(reply), reply)
	}
	for _, reply := range []string{
		"",
		"A red circle on a white background.",
		"7492",
		"I cannot see any image.",
		"749",
	} {
		require.False(t, readsProbeText(reply), reply)
	}
}

// A model that does not read images is given no image: the task ends with a
// permanent error that names the model, and nothing of the image is written.
func TestProcessImageRefusesAModelThatDoesNotReadImages(t *testing.T) {
	forgetVisionVerdicts()
	repo := &attrsChunkRepo{}
	svc := newAttrsTestService(&attrsFileService{body: testPNG(t)}, repo)
	blind := &probeVLM{id: "blind-in-process", replies: []string{"A red circle on a white background."}}
	out := types.JSONMap{}

	err := svc.processImage(context.Background(), &types.ImageMultimodalPayload{
		ImageURL: "local://test.png",
	}, blind, types.VLMConfig{}, noopSpanTracker{}, out)

	require.ErrorIs(t, err, errVisionModelBlind)
	require.ErrorIs(t, err, asynq.SkipRetry)
	require.ErrorContains(t, err, "blind-in-process")
	require.ErrorContains(t, err, "does not read images")
	require.Equal(t, outcomeFailed, out[keyOutcome])
	require.Empty(t, repo.created, "something was written for a model that reads no image")
	require.Equal(t, 1, blind.probes)
	require.Zero(t, blind.others, "the image itself was read by a model that reads no image")
}

// A model that reads images is asked once, however many images it is given,
// and every one of them is read.
func TestProcessImageProbesAModelThatReadsImagesOnce(t *testing.T) {
	forgetVisionVerdicts()
	repo := &attrsChunkRepo{}
	svc := newAttrsTestService(&attrsFileService{body: testPNG(t)}, repo)
	model := &probeVLM{
		id:      "reads-in-process",
		replies: []string{"7491", "7491"},
		other: func(string) (string, error) {
			return "contain.text: block\nDESCRIPTION: a stubbed image\n", nil
		},
	}
	for range 3 {
		out := types.JSONMap{}
		require.NoError(t, svc.processImage(context.Background(), &types.ImageMultimodalPayload{
			ImageURL: "local://test.png",
		}, model, types.VLMConfig{}, noopSpanTracker{}, out))
	}
	require.Equal(t, visionProbeTrials, model.probes, "the model was asked again for every image")
	require.NotEmpty(t, model.others, "no image was read")
	require.NotEmpty(t, repo.created)
}
