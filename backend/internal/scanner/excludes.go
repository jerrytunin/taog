package scanner

import (
	"path"
	"strings"
)

// DefaultExcludeDirs lists directory names/globs skipped by default during indexing.
var DefaultExcludeDirs = []string{
	"node_modules",
	".git",
	".pnpm-store",
	"__pycache__",
	".next",
	".venv",
	"$RECYCLE.BIN",
	"System Volume Information",
	"@eaDir",
	"#recycle",
	".Trash-*",
}

// DefaultExcludeFiles lists OS metadata and Taog's own transient temp files skipped during indexing.
var DefaultExcludeFiles = []string{
	".DS_Store",
	"Thumbs.db",
	".taog-heal-*",
	".taog-link-*",
	".tmp-*.webp",
}

func matchPatternCI(pattern, value string) bool {
	p := strings.ToLower(strings.TrimSpace(pattern))
	if p == "" {
		return false
	}
	v := strings.ToLower(value)
	if !strings.ContainsAny(p, "*?[") {
		return p == v
	}
	ok, err := path.Match(p, v)
	return err == nil && ok
}

func shouldExcludeDir(name, relPath string, patterns []string) bool {
	if len(patterns) == 0 {
		return false
	}
	if len(patterns) == 1 && strings.EqualFold(strings.TrimSpace(patterns[0]), "none") {
		return false
	}
	cleanRel := strings.Trim(strings.ReplaceAll(relPath, `\`, "/"), "/")
	for _, pat := range patterns {
		trimmed := strings.Trim(strings.ReplaceAll(strings.TrimSpace(pat), `\`, "/"), "/")
		if trimmed == "" {
			continue
		}
		if strings.Contains(trimmed, "/") {
			if matchPatternCI(trimmed, cleanRel) || strings.HasPrefix(strings.ToLower(cleanRel), strings.ToLower(trimmed)+"/") {
				return true
			}
			continue
		}
		if matchPatternCI(trimmed, name) {
			return true
		}
	}
	return false
}

func shouldExcludeFile(name string) bool {
	for _, pat := range DefaultExcludeFiles {
		if matchPatternCI(pat, name) {
			return true
		}
	}
	return false
}
