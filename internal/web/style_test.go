package web

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// TestStylesheetsWearTheWarmPalette checks both pages carry WhoToAsk's warm
// browns and oranges in light and dark, and that the navy and green theme the
// owner called another product's style has not crept back.
func TestStylesheetsWearTheWarmPalette(t *testing.T) {
	t.Parallel()
	cool := []string{
		"#080b10", "#0c0f16", "#111621", "#1a2233", "#222c42", "#242f45", "#303b52",
		"#3f4c68", "#14233a", "#f3f6fb", "#97a2b6", "#ccd3e0", "#08131a", "#34d399",
		"#6ee7b7", "rgba(52, 211, 153", "rgba(16, 24, 40", "rgba(180, 195, 220",
	}
	tests := []struct {
		File string
	}{{ // Test 0: The main page.
		File: "style.css",
	}, { // Test 1: The org chart, which does not load the main stylesheet.
		File: "orgchart.css",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			css := strings.ToLower(readStatic(t, test.File))
			for _, value := range cool {
				if strings.Contains(css, value) {
					t.Errorf("%s still carries the cool value %s", test.File, value)
				}
			}
			for _, want := range []string{"--bg: #fffdf9", "--bg: #17100b", "@media (prefers-color-scheme: dark)"} {
				if !strings.Contains(css, want) {
					t.Errorf("%s lost %q, part of the light and dark warm palette", test.File, want)
				}
			}
		})
	}
}

// TestOrgChartAvatarsStayWarm checks every stop in the org chart's avatar
// palette is a warm hue from rust to ochre and holds the cream label above
// 4.5:1, since the avatar sets both its fill and its label in either theme.
func TestOrgChartAvatarsStayWarm(t *testing.T) {
	t.Parallel()
	js := readStatic(t, "orgchart.js")
	start := strings.Index(js, "var avatarPalette = [")
	if start < 0 {
		t.Fatal("the org chart avatar palette is gone; fix this test")
	}
	block := js[start:]
	block = block[:strings.Index(block, "];")]
	stops := regexp.MustCompile(`#[0-9A-Fa-f]{6}`).FindAllString(block, -1)
	if len(stops) == 0 {
		t.Fatal("the org chart avatar palette holds no colors")
	}
	for _, stop := range stops {
		if hue := hexHue(stop); hue < 10 || hue > 45 {
			t.Errorf("avatar stop %s has hue %.1f, outside the warm band 10 to 45", stop, hue)
		}
		if ratio := hexContrast(stop, "#FFFDF9"); ratio < 4.5 {
			t.Errorf("avatar stop %s holds the label at %.2f:1, under 4.5:1", stop, ratio)
		}
	}
}

// TestPageAvatarsStayWarm checks the main page folds each name's hue into the
// warm band before it colors an avatar's fill and label.
func TestPageAvatarsStayWarm(t *testing.T) {
	t.Parallel()
	js := readStatic(t, "app.js")
	folds := regexp.MustCompile(`"hsl\(" \+ \((\d+) \+ hue % (\d+)\)`).FindAllStringSubmatch(js, -1)
	if len(folds) != 2 {
		t.Fatalf("found %d folded avatar hues, want 2 (fill and label)", len(folds))
	}
	for _, fold := range folds {
		base, _ := strconv.Atoi(fold[1])
		span, _ := strconv.Atoi(fold[2])
		if base < 10 || base+span-1 > 45 {
			t.Errorf("avatar hue runs %d to %d, outside the warm band 10 to 45", base, base+span-1)
		}
	}
	if regexp.MustCompile(`"hsl\(" \+ hue `).MatchString(js) {
		t.Error("an avatar color takes the raw hue, which spans the whole wheel")
	}
}

// hexChannels returns the red, green, and blue of a #RRGGBB color, each 0 to 1.
func hexChannels(hex string) (float64, float64, float64) {
	v, _ := strconv.ParseUint(strings.TrimPrefix(hex, "#"), 16, 32)
	return float64(v>>16&0xFF) / 255, float64(v>>8&0xFF) / 255, float64(v&0xFF) / 255
}

// hexHue returns the HSL hue of a #RRGGBB color in degrees.
func hexHue(hex string) float64 {
	r, g, b := hexChannels(hex)
	hi, lo := math.Max(r, math.Max(g, b)), math.Min(r, math.Min(g, b))
	d := hi - lo
	var h float64
	switch {
	case d == 0:
		return 0
	case hi == r:
		h = math.Mod((g-b)/d, 6)
	case hi == g:
		h = (b-r)/d + 2
	default:
		h = (r-g)/d + 4
	}
	h *= 60
	if h < 0 {
		h += 360
	}
	return h
}

// hexContrast returns the WCAG contrast ratio between two #RRGGBB colors.
func hexContrast(a, b string) float64 {
	luminance := func(hex string) float64 {
		lin := func(c float64) float64 {
			if c <= 0.04045 {
				return c / 12.92
			}
			return math.Pow((c+0.055)/1.055, 2.4)
		}
		red, green, blue := hexChannels(hex)
		return 0.2126*lin(red) + 0.7152*lin(green) + 0.0722*lin(blue)
	}
	la, lb := luminance(a), luminance(b)
	return (math.Max(la, lb) + 0.05) / (math.Min(la, lb) + 0.05)
}
