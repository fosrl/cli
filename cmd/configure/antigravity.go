package configure

import (
	"path/filepath"

	"github.com/fosrl/cli/internal/logger"
)

// writeAntigravityConfig sets "modelProvider": "gemini" in Antigravity CLI's
// ~/.gemini/antigravity-cli/settings.json, preserving any other existing keys.
// That switches agy from its Google sign-in to the Gemini API, which is the
// route that honors a custom endpoint.
//
// agy has no settings key for the endpoint or key, and it doesn't read .env
// files, so GOOGLE_GEMINI_BASE_URL and GEMINI_API_KEY can only come from the
// real process environment. Like Codex, we print the export commands instead
// of writing them anywhere.
func writeAntigravityConfig(endpoint string, auth Auth) ([]string, error) {
	path, err := antigravitySettingsPath()
	if err != nil {
		return nil, err
	}

	m, err := readJSONMap(path)
	if err != nil {
		return nil, err
	}

	m["modelProvider"] = "gemini"

	if err := writeJSONMap(path, m); err != nil {
		return nil, err
	}

	// Keyless resources still need GEMINI_API_KEY set: with modelProvider set,
	// agy refuses to start without it.
	logger.Info("Antigravity CLI reads the endpoint and API key from environment variables; run:")
	logger.Info("  %s", exportEnvVarCommand("GOOGLE_GEMINI_BASE_URL", endpoint))
	logger.Info("  %s", exportEnvVarCommand("GEMINI_API_KEY", keyOrPlaceholder(auth)))

	return []string{path}, nil
}

// resetAntigravityConfig removes the modelProvider key writeAntigravityConfig
// sets from ~/.gemini/antigravity-cli/settings.json, preserving every other
// existing key. Removing it returns agy to its default sign-in backend.
func resetAntigravityConfig() ([]string, error) {
	path, err := antigravitySettingsPath()
	if err != nil {
		return nil, err
	}

	m, exists, err := readExistingJSONMap(path)
	if err != nil || !exists {
		return nil, err
	}

	if !deleteKey(m, "modelProvider") {
		return nil, nil
	}
	if err := writeJSONMap(path, m); err != nil {
		return nil, err
	}

	logger.Info("Unset GOOGLE_GEMINI_BASE_URL and GEMINI_API_KEY in your shell if you exported them")

	return []string{path}, nil
}

// antigravitySettingsPath resolves Antigravity CLI's settings file:
// ~/.gemini/antigravity-cli/settings.json, its default on every OS.
func antigravitySettingsPath() (string, error) {
	home, err := homeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".gemini", "antigravity-cli", "settings.json"), nil
}
