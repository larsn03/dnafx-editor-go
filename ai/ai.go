// Package ai generates DNAfx presets from natural language. The model never
// touches wire bytes: it emits constrained JSON (section, effect name,
// display-unit parameters) which is validated and clamped against the
// official catalog, then encoded through the normal preset layer
// (SPEC §8). With no API configured, a built-in recipe bank answers offline.
package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/larsn03/dnafx-editor-go/catalog"
	"github.com/larsn03/dnafx-editor-go/device/preset"
)

// Options for one generation.
type Options struct {
	Prompt    string
	Offline   bool   // force the built-in recipe bank
	Model     string // provider model name (env DNAFX_MODEL)
	BaseURL   string // OpenAI-compatible base (env DNAFX_API_BASE)
	APIKey    string // env DNAFX_API_KEY
	MaxTokens int
}

// Result is a generated preset plus provenance.
type Result struct {
	Preset   *preset.Preset
	Warnings []string
	Source   string // "offline-bank" or "llm:<model>"
}

// Generate turns prompt into a preset for the given generation catalog.
func Generate(ctx context.Context, cat *catalog.Catalog, sp *preset.Spec, o Options) (*Result, error) {
	if o.Prompt == "" {
		return nil, fmt.Errorf("empty prompt")
	}
	if o.Offline || o.APIKey == "" && os.Getenv("DNAFX_API_KEY") == "" {
		p, src, warn := bank(cat, sp, o.Prompt)
		return &Result{Preset: p, Warnings: warn, Source: src}, nil
	}
	return callLLM(ctx, cat, sp, o)
}

// --- provider plumbing (OpenAI-compatible chat completions) ---------------

func callLLM(ctx context.Context, cat *catalog.Catalog, sp *preset.Spec, o Options) (*Result, error) {
	base := first(o.BaseURL, os.Getenv("DNAFX_API_BASE"), "https://api.openai.com/v1")
	key := first(o.APIKey, os.Getenv("DNAFX_API_KEY"))
	model := first(o.Model, os.Getenv("DNAFX_MODEL"), "gpt-4o-mini")
	maxTok := o.MaxTokens
	if maxTok == 0 {
		maxTok = 900
	}

	reqBody := map[string]any{
		"model": model,
		"messages": []map[string]string{
			{"role": "system", "content": systemPrompt(cat)},
			{"role": "user", "content": "Preset brief: " + o.Prompt},
		},
		"temperature":     0.7,
		"max_tokens":      maxTok,
		"response_format": map[string]string{"type": "json_object"},
	}
	buf, _ := json.Marshal(reqBody)
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "POST", strings.TrimSuffix(base, "/")+"/chat/completions", bytes.NewReader(buf))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+key)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("llm request: %w", err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if res.StatusCode != 200 {
		return nil, fmt.Errorf("llm http %d: %s", res.StatusCode, snippet(string(body), 300))
	}
	var chat struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(body, &chat); err != nil || len(chat.Choices) == 0 {
		return nil, fmt.Errorf("llm response not understood: %s", snippet(string(body), 300))
	}
	var parsed Doc
	if err := json.Unmarshal([]byte(extractJSON(chat.Choices[0].Message.Content)), &parsed); err != nil {
		return nil, fmt.Errorf("llm returned invalid preset json: %w", err)
	}
	p, warn, err := Apply(parsed, cat, sp)
	if err != nil {
		return nil, err
	}
	return &Result{Preset: p, Warnings: warn, Source: "llm:" + model}, nil
}

// --- the constrained document ----------------------------------------------

// Doc is the AI output contract (also used by recipe entries).
type Doc struct {
	Name    string         `json:"name"`
	Modules []DocModule    `json:"modules"`
	Exp     map[string]int `json:"exp,omitempty"`
	Notes   string         `json:"notes,omitempty"`
}

type DocModule struct {
	Section string         `json:"section"`
	Effect  string         `json:"effect"` // catalog name, case-insensitive, "NN:" prefix optional
	On      *bool          `json:"on,omitempty"`
	Params  map[string]any `json:"params,omitempty"` // display-unit numbers or enum names
}

// Apply validates doc against cat and materialises a preset. Unknown
// sections/effects are errors; unknown params and out-of-range values are
// warnings (clamped) — generators should be forgiven, the wire never is.
func Apply(doc Doc, cat *catalog.Catalog, sp *preset.Spec) (*preset.Preset, []string, error) {
	p := preset.Empty(sp)
	p.Name = strings.TrimSpace(doc.Name)
	if p.Name == "" {
		p.Name = "AI PRESET"
	}
	if len(p.Name) > sp.NameLen {
		p.Name = p.Name[:sp.NameLen]
	}
	var warn []string
	used := map[string]bool{}
	for _, dm := range doc.Modules {
		idx, sec := findSection(cat, dm.Section)
		if sec == nil {
			return nil, nil, fmt.Errorf("unknown section %q (must be one of %v)", dm.Section, catalog.Sections)
		}
		if used[sec.Name] {
			return nil, nil, fmt.Errorf("section %q specified twice", sec.Name)
		}
		used[sec.Name] = true
		eff := findEffect(sec, dm.Effect)
		if eff == nil {
			return nil, nil, fmt.Errorf("%s: unknown effect %q", sec.Name, dm.Effect)
		}
		mod := &p.Modules[idx]
		mod.Type = eff.Index()
		mod.On = true
		if dm.On != nil {
			mod.On = *dm.On
		}
		for _, par := range eff.Params {
			v, ok := lookupFold(dm.Params, par.Name)
			if !ok {
				continue
			}
			raw, err := toRaw(par, v)
			if err != nil {
				warn = append(warn, fmt.Sprintf("%s/%s: %v", sec.Name, par.Name, err))
				continue
			}
			c := par.ClampRaw(raw)
			if c != raw {
				warn = append(warn, fmt.Sprintf("%s/%s: clamped to range", sec.Name, par.Name))
			}
			if par.Slot < len(mod.Words) {
				mod.Words[par.Slot] = c
			}
		}
		for k := range dm.Params {
			if _, ok := findParam(eff, k); !ok {
				warn = append(warn, fmt.Sprintf("%s/%s: not a parameter of %s, ignored", sec.Name, k, eff.Name))
			}
		}
	}
	for i, k := range preset.ExpKeys {
		if v, ok := doc.Exp[k]; ok {
			p.Exp[i] = v
		}
	}
	return p, warn, nil
}

func toRaw(par catalog.Param, v any) (int, error) {
	switch t := v.(type) {
	case float64:
		if par.Items != nil { // numeric enum value = item index
			return int(t), nil
		}
		return int(t) + par.Shift(), nil // display → raw
	case int:
		return t + par.Shift(), nil
	case int64:
		return int(t) + par.Shift(), nil
	case json.Number:
		n, err := t.Int64()
		if err != nil {
			return 0, fmt.Errorf("%q is not a number", t)
		}
		return int(n) + par.Shift(), nil
	case string:
		if par.Items != nil {
			for i, it := range par.Items {
				if strings.EqualFold(it, strings.TrimSpace(t)) {
					return i, nil
				}
			}
			if n, err := strconv.Atoi(strings.TrimSpace(t)); err == nil {
				return n, nil
			}
			return 0, fmt.Errorf("%q is not one of %v", t, par.Items)
		}
		n, err := strconv.Atoi(strings.TrimSpace(t))
		if err != nil {
			return 0, fmt.Errorf("%q is not a number", t)
		}
		return n + par.Shift(), nil
	default:
		return 0, fmt.Errorf("unsupported value %v", v)
	}
}

func findSection(cat *catalog.Catalog, name string) (int, *catalog.Section) {
	for i, s := range cat.Sections {
		if s != nil && strings.EqualFold(strings.TrimSpace(name), s.Name) {
			return i, s
		}
	}
	return -1, nil
}

func findEffect(sec *catalog.Section, name string) *catalog.Effect {
	n := strings.ToLower(strings.TrimSpace(name))
	if i, err := strconv.Atoi(n); err == nil { // "27" or "01" (1-based label)
		for j := range sec.Effects {
			if sec.Effects[j].ID == i {
				return &sec.Effects[j]
			}
		}
		return nil
	}
	if k := strings.Index(n, ":"); k >= 0 && k <= 3 { // strip "07:"-style prefixes
		n = strings.TrimSpace(n[k+1:])
	}
	for j := range sec.Effects {
		if strings.ToLower(sec.Effects[j].Name) == n {
			return &sec.Effects[j]
		}
	}
	return nil
}

func findParam(eff *catalog.Effect, name string) (catalog.Param, bool) {
	for _, p := range eff.Params {
		if strings.EqualFold(strings.TrimSpace(name), p.Name) {
			return p, true
		}
	}
	return catalog.Param{}, false
}

func lookupFold(m map[string]any, key string) (any, bool) {
	if v, ok := m[key]; ok {
		return v, true
	}
	for k, v := range m {
		if strings.EqualFold(strings.TrimSpace(k), key) {
			return v, true
		}
	}
	return nil, false
}

func systemPrompt(cat *catalog.Catalog) string {
	var b strings.Builder
	b.WriteString(`You design presets for the Harley Benton DNAfx GiT guitar pedal.
Reply ONLY with one JSON object, no prose:
{"name":"<=14 ASCII chars","modules":[{"section":"AMP","effect":"<exact effect name>","params":{"<PARAM>":<number or item name>}}],
 "exp":{"MODULE_CTRL":0,"PARA_CTRL":0,"FUN_SWITCH":0,"VOL_SWITCH":0,"VOL_MIN":0,"VOL_MAX":100}}
Sections (max one entry each): ` + strings.Join(catalog.Sections[:], ", ") + `.
All parameter values are DISPLAY units within the stated ranges.
Available effects and parameters per section (name: PARAM min..max [items]):
`)
	for _, s := range cat.Sections {
		if s == nil {
			continue
		}
		b.WriteString("\n## " + s.Name + "\n")
		for _, e := range s.Effects {
			b.WriteString(e.Name)
			if len(e.Params) > 0 {
				b.WriteString(": ")
				for i, p := range e.Params {
					if i > 0 {
						b.WriteString(", ")
					}
					b.WriteString(p.Name + " " + strconv.Itoa(p.Min) + ".." + strconv.Itoa(p.Max))
					if p.Items != nil && len(p.Items) <= 12 {
						b.WriteString(" [" + strings.Join(p.Items, "|") + "]")
					}
				}
			}
			b.WriteString("\n")
		}
	}
	b.WriteString("\nUse at most 5 active modules; effects not mentioned stay off. Match the brief musically.")
	return b.String()
}

func extractJSON(s string) string {
	i, j := strings.Index(s, "{"), strings.LastIndex(s, "}")
	if i < 0 || j < i {
		return s
	}
	return s[i : j+1]
}

func first(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

func snippet(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
