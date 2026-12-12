package service

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
)

const launcherLanguageFile = "launcher-language.json"

var languageTag = regexp.MustCompile(`^[A-Za-z]{2,8}(-[A-Za-z0-9]{1,8})*$`)

func validLanguageTag(lang string) bool {
	return len(lang) <= 35 && languageTag.MatchString(lang)
}

// LoadLauncherLanguage reads the effective Gizlet language captured by the
// settings program, within the active profile's service state.
func LoadLauncherLanguage(stateDir string) string {
	data, err := os.ReadFile(filepath.Join(stateDir, launcherLanguageFile))
	var lang string
	if err != nil || json.Unmarshal(data, &lang) != nil || !validLanguageTag(lang) {
		return ""
	}
	return lang
}

// SyncLauncherLanguage is called by the settings program which receives
// GIZLET_LANG. The background process cannot read Launcher preferences.
func SyncLauncherLanguage(stateDir, lang string) error {
	if !validLanguageTag(lang) || lang == LoadLauncherLanguage(stateDir) {
		return nil
	}
	return SaveJSON(filepath.Join(stateDir, launcherLanguageFile), lang)
}
