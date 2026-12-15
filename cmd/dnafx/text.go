package main

import (
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/larsn03/dnafx-editor-go/catalog"
	"github.com/larsn03/dnafx-editor-go/device/preset"
)

// renderPreset prints a preset the way the pedal's screen would show it:
// one line per module, parameters in display units (enums by item name).
func renderPreset(w io.Writer, p *preset.Preset, cat *catalog.Catalog) {
	if p.Slot > 0 {
		fmt.Fprintf(w, "P%03d  %q\n", p.Slot, p.Name)
	} else {
		fmt.Fprintf(w, "%q\n", p.Name)
	}
	for i, secName := range catalog.Sections {
		mod := p.Modules[i]
		eff := effectAt(cat, i, mod.Type)
		name := fmt.Sprintf("(effect %d)", mod.Type)
		if eff != nil {
			name = fmt.Sprintf("%02d:%s", eff.ID, eff.Name)
		}
		if !mod.On {
			fmt.Fprintf(w, " %d %-8s %-28s  off\n", i+1, secName, name)
			continue
		}
		fmt.Fprintf(w, " %d %-8s %-28s  ON\n", i+1, secName, name)
		if eff == nil {
			continue
		}
		var parts []string
		for _, par := range eff.Params {
			if par.Slot >= len(mod.Words) {
				continue
			}
			parts = append(parts, fmtParam(par, mod.Words[par.Slot]))
		}
		for len(parts) > 0 {
			n := min(3, len(parts))
			fmt.Fprintf(w, "          %s\n", strings.Join(parts[:n], "  "))
			parts = parts[n:]
		}
	}
	fmt.Fprintf(w, " EXP    %s\n", strings.Join(map6(p), " "))
}

func fmtParam(par catalog.Param, raw int) string {
	if par.Items != nil {
		item := "?"
		if raw >= 0 && raw < len(par.Items) {
			item = par.Items[raw]
		} else {
			item = "idx " + strconv.Itoa(raw)
		}
		return fmt.Sprintf("%-8s %s", par.Name, item)
	}
	disp := raw - par.Shift()
	unit := par.Unit
	if unit != "" && unit != "%" {
		unit = " " + unit
	}
	return fmt.Sprintf("%-8s %d%s", par.Name, disp, unit)
}

func effectAt(cat *catalog.Catalog, section, typ int) *catalog.Effect {
	if section < 0 || section >= 9 || cat.Sections[section] == nil {
		return nil
	}
	sec := cat.Sections[section]
	if typ < 0 || typ >= len(sec.Effects) {
		return nil
	}
	return &sec.Effects[typ]
}

func map6(p *preset.Preset) []string {
	var out []string
	for i, k := range preset.ExpKeys {
		out = append(out, fmt.Sprintf("%s=%d", k, p.Exp[i]))
	}
	return out
}
