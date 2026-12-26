package assistant

import (
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/lazyre"
)

// CategoriesEnv is the environment variable carrying an assistant process's
// manager-attested information categories (#13246).
const CategoriesEnv = "PERSONA_CATEGORIES"

// categoryPattern is one information category name (lowercase ASCII letters, digits and underscores, starting with a
// letter: health, finance, relationships, emotion, legal_id, and future manager-versioned categories).
var categoryPattern = lazyre.New(`^[a-z][a-z0-9_]{0,31}$`)

// CategoriesValue normalizes cats into a sorted, deduplicated comma-separated value, or returns ok=false when any
// entry is not a valid category token (the caller then leaves PERSONA_CATEGORIES unset).
func CategoriesValue(cats []string) (string, bool) {
	if len(cats) == 0 {
		return "", true
	}
	out := make([]string, 0, len(cats))
	for _, c := range cats {
		if !categoryPattern.MatchString(c) {
			return "", false
		}
		if !slices.Contains(out, c) {
			out = append(out, c)
		}
	}
	slices.Sort(out)
	return strings.Join(out, ","), true
}

// CategoriesFromEnv extracts the PERSONA_CATEGORIES (value, known) state put into a spawned process's environment slice.
func CategoriesFromEnv(env []string) (string, bool) {
	for i := len(env) - 1; i >= 0; i-- {
		if v, ok := strings.CutPrefix(env[i], CategoriesEnv+"="); ok {
			return v, true
		}
	}
	return "", false
}

// CategoriesStricter reports whether want requires stricter category protection than have:
// either want is unknown while have was known, or want includes any category token absent from have.
// When have is already unknown (PERSONA_CATEGORIES absent), the process is already fail-closed.
func CategoriesStricter(haveValue string, haveKnown bool, wantValue string, wantKnown bool) bool {
	if !haveKnown {
		return false
	}
	if !wantKnown {
		return true
	}
	if wantValue == "" || wantValue == haveValue {
		return false
	}
	var haveList []string
	if haveValue != "" {
		haveList = strings.Split(haveValue, ",")
	}
	for c := range strings.SplitSeq(wantValue, ",") {
		if !slices.Contains(haveList, c) {
			return true
		}
	}
	return false
}
