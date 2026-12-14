// SPDX-License-Identifier: Apache-2.0
package gemini

import (
	"fmt"
	"strings"
)

// Three jobs of Nano Banana 3 have no task in Google's API: they are prompts
// to the model itself, with a PNG asked for and, for layers and maps, high
// thinking (Gemini API's image generation page, Layer decomposition, Object
// segmentation and Promptable dense visual perception, read 14 December
// 2026). The words below are Google's own examples, with the person's put in.
// The shape is left out: an edit comes in the shape of its picture.

// recipe is the prompt of such a job and what it goes with when the run
// does not say.
type recipe struct {
	say        func(words string, settings map[string]any) string
	background string
	thinking   string
}

const (
	defaultLayers = 4
	recipeSize    = "2K"
	recipeType    = "image/png"
	layersOffer   = "gemini-nano-banana-3-layers"
)

var recipes = map[string]recipe{
	layersOffer:                   {say: sayLayers, thinking: "high"},
	"gemini-nano-banana-3-cutout": {say: sayCutout, background: "transparent"},
	"gemini-nano-banana-3-maps":   {say: sayMap, thinking: "high"},
}

// A transparent background is left out of a split: it would clear the
// repainted base too.
func sayLayers(words string, settings map[string]any) string {
	n := defaultLayers
	if v, ok := number(settings["max_layers"]); ok {
		n = int(v)
	}
	s := fmt.Sprintf("Decompose this image into %d separate full-canvas registered layers, returning one image per layer in order, "+
		"keeping every element at its EXACT original pixel coordinates and scale (do not re-center, enlarge, or crop any layer): "+
		"first the clean, fully inpainted background with all foreground subjects and text removed, "+
		"then each foreground subject, prop or lettering isolated at its exact original position and size on a transparent background.", n)
	if words != "" {
		s += " Separate these onto layers of their own: " + words
	}
	return s
}

func sayCutout(words string, _ map[string]any) string {
	if words == "" {
		return "Segment and extract only the main subject of this image onto a transparent background. " +
			"Keep it at its original canvas position, scale, lighting, and edge detail. " +
			"Remove all other objects, shadows, and background."
	}
	return "Extract full-canvas transparent cutouts from this image, returning one image per object in order. " +
		"Keep each object at its original position, scale, lighting, and edge detail on a transparent background, " +
		"and remove all other objects, shadows, and background. The objects to extract: " + words
}

// The colours of a depth map are Google's: each names a distance, so a map
// reads back into meters (docs/agents.md).
func sayMap(words string, settings map[string]any) string {
	kind, _ := settings["map_kind"].(string)
	var s string
	switch kind {
	case "objects":
		const rest = " in a distinct solid color, the other pixels will be solid black. No gradients, no borders, just solid colors."
		if words == "" {
			return "Segment each separate object of this image" + rest
		}
		return "Segment each object described here" + rest + " The objects: " + words
	case "normals":
		s = "Generate a camera-space 3D surface normal map aligned 1:1 with every pixel of this image " +
			"(+x right, +y up, +z toward viewer; R = (1 - nx)/2 * 255, G = (1 + ny)/2 * 255, B = (1 + nz)/2 * 255): " +
			"camera-facing (+Z) is light blue (128, 128, 255), left-facing (-X) is pinkish red (255, 128, 128), " +
			"right-facing (+X) is teal (0, 128, 128), upward-facing (+Y) is light green (128, 255, 128), " +
			"downward-facing (-Y) is purple (128, 0, 128), tilted up+camera is pale cyan (128, 218, 218), " +
			"tilted left+camera is orchid pink (218, 128, 218), and tilted right+camera is medium blue (37, 128, 218), " +
			"blending smoothly across curves while stripping away all lighting, shadows, and textures."
	default:
		s = "Produce a metric depth map of this image using a continuous rainbow gradient: black at 0m, dark red at 0.38m, " +
			"red at 0.80m, orange at 1.28m, yellow at 1.83m, yellow-green at 2.47m, green at 3.23m, aquamarine at 4.14m, " +
			"cyan at 5.28m, sky blue at 6.73m, blue at 8.71m, violet at 11.6m, magenta at 16.5m, pink at 27.4m, " +
			"pale pink at 50m, and white at infinity. Blend depth smoothly without original colors, textures, or shadows."
	}
	if words != "" {
		s += " " + words
	}
	return s
}

// cook puts a recipe into the plan of a run on one picture.
func (r recipe) cook(p *plan, words string, settings map[string]any, format *responseFormat, config *generationConfig) {
	p.prompt = r.say(strings.TrimSpace(words), settings)
	format.MimeType, format.Background = recipeType, r.background
	if format.ImageSize == "" {
		format.ImageSize = recipeSize
	}
	if config.ThinkingLevel == "" {
		config.ThinkingLevel = r.thinking
	}
}
