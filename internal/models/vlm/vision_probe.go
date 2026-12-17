package vlm

// Telling a model that reads images from one that does not.
//
// A model that takes no image answers a prompt about one all the same: it
// describes what a picture of that kind is usually like, so every picture of a
// knowledge base comes back described in the same words. Nothing in the request
// fails, and the invented words are written into the gallery as if they had
// been read. A model's own row says nothing reliable of this — a text-only
// model can be saved as one that reads images — and neither does a request
// that was answered: the reply only says the model was reached.
//
// So a vision model is shown a picture of known content — four digits no model
// can guess — and asked what it says. One that does not read it is given no
// image at all: the caller fails the work and says which model to change.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"strings"
	"sync"
	"time"

	"github.com/Tencent/WeKnora/internal/logger"
	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"
)

// ErrReadsNoImages is a model that was asked to read a picture of known
// content and did not: it takes no image, or takes one and answers from
// imagination. The same model answers the same way to every image, so the work
// that met it is not worth asking again.
var ErrReadsNoImages = errors.New("the model does not read images")

const (
	// VisionProbeText is what the probe image says. Four digits: a model that
	// does not read the image has one chance in ten thousand of naming them.
	VisionProbeText = "7491"
	// VisionProbePrompt asks for the digits and nothing else, in words any
	// model reads the same way.
	VisionProbePrompt = "Read the text shown in the image. Reply with those characters only, nothing else."

	// visionProbeTrials is how many times a model is asked before it is taken
	// for one that reads images: every answer has to name the digits.
	visionProbeTrials = 2
	// visionProbeTTL is how long what a model answered is kept. A model changed
	// for one that reads images is found out within that time, and a knowledge
	// base's images do not each have to prove what was already known.
	visionProbeTTL = 10 * time.Minute
)

var (
	visionProbeOnce sync.Once
	visionProbePNG  []byte
	visionProbeErr  error
	// visionVerdicts is what each model was last found to do, by its id.
	visionVerdicts sync.Map
)

// visionVerdict is what a model was found to do, and when it was asked.
type visionVerdict struct {
	reads bool
	at    time.Time
}

// visionProbeImage is a picture of VisionProbeText: black digits on white,
// drawn small and scaled up so that any model that reads images can make it
// out.
func visionProbeImage() ([]byte, error) {
	visionProbeOnce.Do(func() {
		small := image.NewRGBA(image.Rect(0, 0, 44, 18))
		draw.Draw(small, small.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
		drawer := &font.Drawer{
			Dst:  small,
			Src:  image.NewUniform(color.Black),
			Face: basicfont.Face7x13,
			Dot:  fixed.P(3, 13),
		}
		drawer.DrawString(VisionProbeText)
		// Nearest neighbour, eight times over: edges stay crisp, and the
		// digits end up large enough to read at a glance.
		const scale = 8
		large := image.NewRGBA(image.Rect(0, 0, small.Bounds().Dx()*scale, small.Bounds().Dy()*scale))
		for y := 0; y < large.Bounds().Dy(); y++ {
			for x := 0; x < large.Bounds().Dx(); x++ {
				large.Set(x, y, small.At(x/scale, y/scale))
			}
		}
		var buffer bytes.Buffer
		if err := png.Encode(&buffer, large); err != nil {
			visionProbeErr = fmt.Errorf("draw the vision probe image: %w", err)
			return
		}
		visionProbePNG = buffer.Bytes()
	})
	return visionProbePNG, visionProbeErr
}

// readsProbeText reports whether a reply names what the probe image says. Only
// the digits are read, so that a model answering in its own language, with
// punctuation or with the digits spaced out, is understood all the same.
func readsProbeText(reply string) bool {
	digits := strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, reply)
	return strings.Contains(digits, VisionProbeText)
}

// probeModelKey is what a model is known by in what was kept of earlier probes:
// its id, or its name for a model that has none.
func probeModelKey(model VLM) string {
	if id := strings.TrimSpace(model.GetModelID()); id != "" {
		return id
	}
	return strings.TrimSpace(model.GetModelName())
}

// ProbeReadsImages asks model to read a picture of known content and reports
// whether it did. It asks every time, whatever was kept of earlier probes: an
// administrator who changed a model's endpoint and tests it again at once is
// not to be answered from before the change. What it finds is kept, for
// ReadsImages.
//
// An error is the probe's own failing — the model could not be asked, or
// answered within its output allowance — and says nothing of whether it reads
// images. Nothing is kept of it.
func ProbeReadsImages(ctx context.Context, model VLM) (bool, error) {
	probe, err := visionProbeImage()
	if err != nil {
		return false, err
	}
	// Thinking is off, as it is for the first call the pipeline makes of a
	// model: a reasoning model that spends its budget before its answer would
	// read as one that cannot see. A reply that budget cut off is reported as
	// cut off, not as a model that saw nothing.
	off := false
	options := &PredictOptions{Thinking: &off, RejectTruncated: true}
	name, key := model.GetModelName(), probeModelKey(model)
	reads := true
	for range visionProbeTrials {
		reply, err := model.PredictWithOptions(ctx, [][]byte{probe}, VisionProbePrompt, options)
		if err != nil {
			return false, fmt.Errorf("ask the model to read the probe image: %w", err)
		}
		if !readsProbeText(reply) {
			logger.Warnf(ctx, "[VLM] model %s (%s) did not read the probe image: %q",
				name, key, clipRunes(strings.TrimSpace(reply), 200))
			reads = false
			break
		}
	}
	if key != "" {
		visionVerdicts.Store(key, visionVerdict{reads: reads, at: time.Now()})
	}
	return reads, nil
}

// ReadsImages reports whether model reads images: from what an earlier probe
// found while that still stands, and from asking it otherwise.
func ReadsImages(ctx context.Context, model VLM) (bool, error) {
	if key := probeModelKey(model); key != "" {
		if known, ok := visionVerdicts.Load(key); ok {
			if verdict, ok := known.(visionVerdict); ok && time.Since(verdict.at) < visionProbeTTL {
				return verdict.reads, nil
			}
		}
	}
	return ProbeReadsImages(ctx, model)
}

// ResetVisionVerdictsForTest drops what was kept of earlier probes.
func ResetVisionVerdictsForTest() {
	visionVerdicts = sync.Map{}
}

// clipRunes is the first n runes of s, which keeps a log line short when a
// model answers at length.
func clipRunes(s string, n int) string {
	runes := []rune(s)
	if len(runes) <= n {
		return s
	}
	return string(runes[:n])
}
