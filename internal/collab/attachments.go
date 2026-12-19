package collab

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"image/png"
	"slices"
	"strings"
)

// Vision is approved alongside a single reviewed task. It is deliberately
// outside Context, which is also rendered into text-only prompts.
type Picture struct {
	Path string `json:"path"`
	PNG  string `json:"png"`
}
type Vision struct {
	Images     []Picture `json:"images"`
	Recipients []string  `json:"recipients"`
}

var errPictures = errors.New("Review the image recipients. Use up to four PNG images totaling 6 MiB and provide descriptions for text-only participants.")

func (v *Vision) For(id string) []Picture {
	if v == nil || !slices.Contains(v.Recipients, id) {
		return nil
	}
	return v.Images
}
func (v *Vision) Validate(c Context, ids []string) error {
	if v == nil {
		return nil
	}
	if len(v.Images) < 1 || len(v.Images) > 4 || len(v.Recipients) == 0 || len(v.Recipients) > len(ids) {
		return errPictures
	}
	for i, id := range v.Recipients {
		if id == "" || !slices.Contains(ids, id) || slices.Contains(v.Recipients[:i], id) {
			return errPictures
		}
	}
	seen := map[string]bool{}
	for _, im := range v.Images {
		idx := slices.IndexFunc(c.Files, func(f File) bool { return im.Path == f.Path })
		if idx < 0 || seen[im.Path] || len(v.Recipients) < len(ids) && strings.TrimSpace(c.Files[idx].Text) == "" {
			return errPictures
		}
		seen[im.Path] = true
	}
	return ValidatePictures(v.Images)
}
func ValidatePictures(images []Picture) error {
	budget := 6 << 20
	if len(images) > 4 {
		return errPictures
	}
	for _, im := range images {
		if im.PNG == "" || len(im.PNG) > base64.StdEncoding.EncodedLen(budget) || strings.ContainsAny(im.PNG, "\r\n") {
			return errPictures
		}
		data, err := base64.StdEncoding.Strict().DecodeString(im.PNG)
		if err != nil || len(data) > budget {
			return errPictures
		}
		budget -= len(data)
		cfg, err := png.DecodeConfig(bytes.NewReader(data))
		if err != nil || cfg.Width > 2048 || cfg.Height > 2048 {
			return errPictures
		}
		reader := bytes.NewReader(data)
		if _, err = png.Decode(reader); err != nil || reader.Len() != 0 {
			return errPictures
		}
	}
	return nil
}

// Only the current native invocation receives its approved input.
type NativeInput struct {
	Images   []Picture `json:"images,omitempty"`
	Extended bool      `json:"extended,omitempty"`
}
type inputKey struct{}

func WithInput(ctx context.Context, input NativeInput) context.Context {
	return context.WithValue(ctx, inputKey{}, input)
}
func Input(ctx context.Context) NativeInput { in, _ := ctx.Value(inputKey{}).(NativeInput); return in }
