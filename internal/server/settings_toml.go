package server

import (
	"bytes"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"
)

// encodeSettings keeps the same section and option order as the settings page.
// Encode each assignment with the TOML encoder so it handles quoting and escaping.
func encodeSettings(w io.Writer, st *settingsState) error {
	var buf bytes.Buffer
	enc := toml.NewEncoder(&buf)
	for i, section := range settingsSections {
		if i > 0 {
			buf.WriteByte('\n')
		}
		fmt.Fprintf(&buf, "[%s]\n", toml.Key{section.TOMLTable})
		for _, def := range section.Options {
			buf.WriteString("  ")
			if err := enc.Encode(map[string]string{def.TOMLKey: st.valueID(def)}); err != nil {
				return err
			}
		}
	}
	_, err := buf.WriteTo(w)
	return err
}

func decodeSettings(path string) (settingsState, []string, error) {
	st := defaultSettings()
	var tables map[string]any
	if _, err := toml.DecodeFile(path, &tables); err != nil {
		return st, nil, fmt.Errorf("could not parse config: %w", err)
	}
	var warnings []string
	for _, name := range slices.Sorted(maps.Keys(tables)) {
		idx := slices.IndexFunc(settingsSections, func(section settingsSection) bool {
			return strings.EqualFold(name, section.TOMLTable)
		})
		if idx < 0 {
			warnings = append(warnings, fmt.Sprintf("unknown config section %q", name))
			continue
		}
		fields, ok := tables[name].(map[string]any)
		if !ok {
			return st, nil, fmt.Errorf("could not parse config: %s must be a table", name)
		}
		warnings = append(warnings, decodeSettingsSection(fields, settingsSections[idx], &st)...)
	}
	return st, warnings, nil
}

func decodeSettingsSection(fields map[string]any, section settingsSection, st *settingsState) []string {
	var warnings []string
	for _, name := range slices.Sorted(maps.Keys(fields)) {
		path := section.TOMLTable + "." + name
		option := slices.IndexFunc(section.Options, func(def settingDef) bool {
			return strings.EqualFold(name, def.TOMLKey)
		})
		if option < 0 {
			if !obsoleteColorSetting(section.TOMLTable, strings.ToLower(name)) {
				warnings = append(warnings, fmt.Sprintf("unknown config key %q", path))
			}
			continue
		}
		value, ok := fields[name].(string)
		if !ok {
			warnings = append(warnings, fmt.Sprintf("config value for %q must be a string", path))
			continue
		}
		if value == "" {
			continue
		}
		def := section.Options[option]
		idx := slices.IndexFunc(def.Values, func(choice settingValue) bool {
			return value == choice.ID || value == choice.Legacy
		})
		if idx < 0 {
			warnings = append(warnings, fmt.Sprintf("unknown config value %q for %q", value, path))
			continue
		}
		st.values[def.ID] = idx
	}
	return warnings
}

// These overrides were retired when themes took ownership of all colors.
func obsoleteColorSetting(section, key string) bool {
	return (section == "appearance" && (key == "status_bar_color" || key == "active_pane_border")) ||
		(section == "copy" && key == "status_line_color")
}
