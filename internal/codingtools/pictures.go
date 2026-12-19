package codingtools

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"llmr.local/internal/collab"
	"llmr.local/internal/strictjson"
)

var errImageInput = errors.New("Could not prepare an image for the installed CLI. Review the selected recipients or share a description.")

// The CLI gets the same bytes the user approved, never the original path.
// Only the Codex adapter needs files. Use private, random, short-lived copies
// outside the working directory. Delete only the files we actually created.
func preparePictures(ctx context.Context, tool string, args []string, prompt string) ([]string, string, func(), error) {
	images := collab.Input(ctx).Images
	var files []string
	clean := func() {
		for _, name := range files {
			_ = os.Remove(name)
		}
	}
	if len(images) == 0 {
		return args, prompt, clean, nil
	}
	if tool == "claude" {
		index := slices.Index(args, "--output-format")
		if index < 0 || index+1 >= len(args) {
			return nil, "", clean, errImageInput
		}
		args = slices.Clone(args)
		args[index+1] = "stream-json"
		if !slices.Contains(args, "--verbose") {
			args = append(args, "--verbose")
		}
		args = append(args, "--input-format", "stream-json")
		type obj = map[string]any
		parts := []obj{{"type": "text", "text": prompt}}
		for _, picture := range images {
			parts = append(parts, obj{"type": "image", "source": obj{"type": "base64", "media_type": "image/png", "data": picture.PNG}})
		}
		data, err := json.Marshal(obj{"type": "user", "message": obj{"role": "user", "content": parts}})
		if err != nil {
			return nil, "", clean, errImageInput
		}
		return args, string(data), clean, nil
	}
	if tool != "codex" || len(args) == 0 || args[0] != "exec" || !filepath.IsAbs(os.TempDir()) || strings.Contains(os.TempDir(), ",") {
		return nil, "", clean, errImageInput
	}
	// Place --image before other flags to keep the trailing stdin '-' separate.
	result := []string{"exec"}
	for _, im := range images {
		data, err := base64.StdEncoding.DecodeString(im.PNG)
		if err != nil || ctx.Err() != nil {
			return nil, "", clean, errImageInput
		}
		file, err := os.CreateTemp("", "llmr-picture-*.png")
		if err != nil {
			return nil, "", clean, errImageInput
		}
		files = append(files, file.Name())
		_, err = file.Write(data)
		closeErr := file.Close()
		if err != nil || closeErr != nil {
			return nil, "", clean, errImageInput
		}
		result = append(result, "--image", file.Name())
	}
	return append(result, args[1:]...), prompt, clean, nil
}

// Project turns normally use --output-format json. With structured image
// input Claude requires streaming output. Preserve the existing final result
// checks and do not expose any intermediate tool transcript.
func pictureResult(raw []byte) ([]byte, error) {
	scanner := bufio.NewScanner(bytes.NewReader(raw))
	scanner.Buffer(nil, 8<<20)
	var result []byte
	for scanner.Scan() {
		var event groupEvent
		if result != nil || strictjson.Decode(scanner.Bytes(), &event) != nil || event.Type == "" ||
			event.APIKeySource != "" && event.APIKeySource != "none" || event.Rate.IsUsingOverage || len(event.MCP) > 0 {
			return nil, errReport
		}
		if event.Type == "result" {
			result = bytes.Clone(scanner.Bytes())
		}
	}
	if result == nil || scanner.Err() != nil {
		return nil, errReport
	}
	return result, nil
}
