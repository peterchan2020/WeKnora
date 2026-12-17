package vlm

// The probe that tells a model that reads images from one that does not: what a
// model is shown, what counts as reading it, and what is kept of the answer.

import (
	"bytes"
	"context"
	"errors"
	"image/png"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// probeVLM is a vision model that answers as told: what it says of the probe
// image, one reply per probe, and what it was asked with.
type probeVLM struct {
	id      string
	name    string
	replies []string
	// err fails every call, the probe included.
	err error

	probes  int
	shown   [][]byte
	options []*PredictOptions
}

func (p *probeVLM) Predict(ctx context.Context, images [][]byte, prompt string) (string, error) {
	return p.PredictWithOptions(ctx, images, prompt, nil)
}

func (p *probeVLM) PredictWithOptions(
	_ context.Context, images [][]byte, prompt string, options *PredictOptions,
) (string, error) {
	if prompt != VisionProbePrompt {
		return "", errors.New("asked something other than the probe")
	}
	p.probes++
	p.shown = append(p.shown, images...)
	p.options = append(p.options, options)
	if p.err != nil {
		return "", p.err
	}
	return p.replies[min(p.probes-1, len(p.replies)-1)], nil
}

func (p *probeVLM) GetModelName() string { return p.name }
func (p *probeVLM) GetModelID() string   { return p.id }

var _ VLM = (*probeVLM)(nil)

// forgetVisionVerdicts drops what was kept of earlier probes, so that each
// test starts from nothing known of any model.
func forgetVisionVerdicts() { ResetVisionVerdictsForTest() }

// The probe image is a picture any model that reads images can make out: black
// digits on white, large enough to read at a glance, and valid PNG.
func TestVisionProbeImageShowsDigits(t *testing.T) {
	probe, err := visionProbeImage()
	require.NoError(t, err)
	decoded, err := png.Decode(bytes.NewReader(probe))
	require.NoError(t, err)
	require.Positive(t, decoded.Bounds().Dx())
	require.Positive(t, decoded.Bounds().Dy())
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
// something else does not, and is not asked again.
func TestProbeReadsImages(t *testing.T) {
	forgetVisionVerdicts()
	ctx := context.Background()

	reads := &probeVLM{id: "reads", replies: []string{"7491", "The text is 7 4 9 1."}}
	ok, err := ProbeReadsImages(ctx, reads)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, visionProbeTrials, reads.probes, "a model that reads is asked until it has read twice")
	require.Len(t, reads.shown, visionProbeTrials, "every trial shows the picture")
	require.NotEmpty(t, reads.shown[0])
	require.Len(t, reads.options, visionProbeTrials)
	for _, options := range reads.options {
		require.NotNil(t, options.Thinking)
		require.False(t, *options.Thinking, "the probe is asked with thinking off")
		require.True(t, options.RejectTruncated, "a reply cut off is not an answer")
	}

	// A check asks every time: it is not answered from before a model changed.
	_, err = ProbeReadsImages(ctx, reads)
	require.NoError(t, err)
	require.Equal(t, 2*visionProbeTrials, reads.probes, "the check asked again")

	blind := &probeVLM{id: "blind", replies: []string{"A red circle on a white background."}}
	ok, err = ProbeReadsImages(ctx, blind)
	require.NoError(t, err)
	require.False(t, ok)
	require.Equal(t, 1, blind.probes, "a model that did not read is not asked again")

	// One answer that reads is not enough: a model has to read it every time.
	guess := &probeVLM{id: "guess", replies: []string{"7491", "a blue square"}}
	ok, err = ProbeReadsImages(ctx, guess)
	require.NoError(t, err)
	require.False(t, ok, "a model that read once and then did not does not read")
}

// ReadsImages answers from what a probe found while that stands, so a knowledge
// base's images do not each ask, and asks again once it no longer does.
func TestReadsImagesKeepsWhatTheModelAnswered(t *testing.T) {
	forgetVisionVerdicts()
	ctx := context.Background()

	model := &probeVLM{id: "model", replies: []string{"7491", "7491"}}
	ok, err := ReadsImages(ctx, model)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, visionProbeTrials, model.probes)

	ok, err = ReadsImages(ctx, model)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, visionProbeTrials, model.probes, "the model was asked again for what was already known")

	visionVerdicts.Store("model", visionVerdict{reads: true, at: time.Now().Add(-visionProbeTTL)})
	_, err = ReadsImages(ctx, model)
	require.NoError(t, err)
	require.Equal(t, 2*visionProbeTrials, model.probes, "an answer that no longer stands is asked for again")

	// A model that read nothing is not asked again either...
	blind := &probeVLM{id: "blind", replies: []string{"A red circle on a white background."}}
	ok, err = ReadsImages(ctx, blind)
	require.NoError(t, err)
	require.False(t, ok)
	ok, err = ReadsImages(ctx, blind)
	require.NoError(t, err)
	require.False(t, ok)
	require.Equal(t, 1, blind.probes)

	// ...until a check finds it changed: what the check asked is what is kept.
	blind.replies = []string{"7491", "7491"}
	ok, err = ProbeReadsImages(ctx, blind)
	require.NoError(t, err)
	require.True(t, ok)
	ok, err = ReadsImages(ctx, blind)
	require.NoError(t, err)
	require.True(t, ok)

	// A model with no id is known by its name; one with neither is asked every time.
	named := &probeVLM{name: "inline-vlm", replies: []string{"7491", "7491"}}
	for range 2 {
		ok, err = ReadsImages(ctx, named)
		require.NoError(t, err)
		require.True(t, ok)
	}
	require.Equal(t, visionProbeTrials, named.probes)

	anonymous := &probeVLM{replies: []string{"7491", "7491"}}
	for range 2 {
		ok, err = ReadsImages(ctx, anonymous)
		require.NoError(t, err)
		require.True(t, ok)
	}
	require.Equal(t, 2*visionProbeTrials, anonymous.probes)
}

// A model that could not be asked says nothing of whether it reads images: the
// error is the caller's to retry, and nothing is kept of it.
func TestProbeReadsImagesLeavesAFailedProbeUndecided(t *testing.T) {
	forgetVisionVerdicts()
	ctx := context.Background()
	down := &probeVLM{id: "down", err: errors.New("the provider is down")}
	ok, err := ProbeReadsImages(ctx, down)
	require.ErrorContains(t, err, "the provider is down")
	require.False(t, ok)
	require.Equal(t, 1, down.probes)

	// A reply the output allowance cut off is the probe's failing as well: it
	// says the model ran out of room, not that it cannot see.
	down.err = ErrTruncatedCompletion
	_, err = ReadsImages(ctx, down)
	require.ErrorIs(t, err, ErrTruncatedCompletion)

	// Nothing was kept of either: the model is asked again, and answered.
	down.err = nil
	down.replies = []string{"7491", "7491"}
	ok, err = ReadsImages(ctx, down)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, 4, down.probes)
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
