package service

// Telling a model that reads images from one that does not.
//
// A model that takes no image answers a prompt about one all the same: it
// describes what a picture of that kind is usually like, so every picture of a
// knowledge base comes back described in the same words. Nothing in the request
// fails, and the invented words are written into the gallery as if they had
// been read. A model's own row says nothing reliable of this — a text-only
// model can be saved as one that reads images.
//
// So before an image is read, the model is shown a picture of known content —
// four digits no model can guess — and asked what it says. A model that does
// not read it is given no image at all: the task ends with a permanent error
// that names the model to change, and nothing is written.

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
	"github.com/Tencent/WeKnora/internal/models/vlm"
	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"
)

// errVisionModelBlind is a model that was asked to read a picture of known
// content and did not: it takes no image, or takes one and answers from
// imagination. It is permanent — the same model answers the same way to every
// image — so the task that met it is archived rather than retried.
var errVisionModelBlind = errors.New("the model does not read images")

const (
	// visionProbeText is what the probe image says. Four digits: a model that
	// does not read the image has one chance in ten thousand of naming them.
	visionProbeText = "7491"
	// visionProbeTrials is how many times a model is asked before it is taken
	// for one that does not read images: every answer has to name the digits.
	visionProbeTrials = 2
	// visionProbeTTL is how long what a model answered is kept. A model changed
	// for one that reads images is found out within that time, and a knowledge
	// base's images do not each have to prove what was already known.
	visionProbeTTL = 10 * time.Minute
	// visionProbePrompt asks for the digits and nothing else, in words any
	// model reads the same way.
	visionProbePrompt = "Read the text shown in the image. Reply with those characters only, nothing else."
)

var (
	visionProbeOnce sync.Once
	visionProbePNG  []byte
	visionProbeErr  error
	// visionVerdicts is what each model was last found to do, by model id.
	visionVerdicts sync.Map
)

// visionProbeImage is a picture of visionProbeText: black digits on white,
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
		drawer.DrawString(visionProbeText)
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
	return strings.Contains(digits, visionProbeText)
}

// modelReadsImages tells whether model reads images, asking it with a picture
// of known content when that is not known already. An error is the probe's own
// failing — the model could not be asked — and says nothing of whether it
// reads images; it is the caller's to retry.
func modelReadsImages(ctx context.Context, model vlm.VLM) (bool, error) {
	id := strings.TrimSpace(model.GetModelID())
	if id == "" {
		id = strings.TrimSpace(model.GetModelName())
	}
	if id != "" {
		if known, ok := visionVerdicts.Load(id); ok {
			if verdict, ok := known.(visionVerdict); ok && time.Since(verdict.at) < visionProbeTTL {
				return verdict.reads, nil
			}
		}
	}
	probe, err := visionProbeImage()
	if err != nil {
		return false, err
	}
	// Thinking is off, as it is for the first call the pipeline makes of a
	// model: a reasoning model that spends its budget before its answer would
	// read as one that cannot see.
	off := false
	options := &vlm.PredictOptions{Thinking: &off}
	reads := true
	for trial := 1; trial <= visionProbeTrials; trial++ {
		reply, err := model.PredictWithOptions(ctx, [][]byte{probe}, visionProbePrompt, options)
		if err != nil {
			return false, fmt.Errorf("ask the model to read the probe image: %w", err)
		}
		if !readsProbeText(reply) {
			logger.Warnf(ctx, "[ImageMultimodal] model %s (%s) did not read the probe image: %q",
				model.GetModelName(), id, cutRunes(strings.TrimSpace(reply), 200))
			reads = false
			break
		}
	}
	if id != "" {
		visionVerdicts.Store(id, visionVerdict{reads: reads, at: time.Now()})
	}
	return reads, nil
}

// visionVerdict is what a model was found to do, and when it was asked.
type visionVerdict struct {
	reads bool
	at    time.Time
}
