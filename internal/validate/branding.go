package validate

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Branding limits.
const (
	MaxAppName      = 40  // runes
	MaxLoginBanner  = 500 // runes
	MaxBannerLines  = 10
	DefaultAppName  = "BoxShip"
	MaxLogoBytes    = 1 << 20
	MaxFaviconBytes = 256 << 10
)

var reAccentColor = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// brandingTextOK reports whether s is valid UTF-8 without control (Cc),
// format (Cf: bidi overrides, zero-width marks) or line/paragraph separator
// characters. allowNewline lets "\n" through (the login banner).
func brandingTextOK(s string, allowNewline bool) bool {
	if !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if r == '\n' && allowNewline {
			continue
		}
		if unicode.Is(unicode.Cc, r) || unicode.Is(unicode.Cf, r) ||
			unicode.Is(unicode.Zl, r) || unicode.Is(unicode.Zp, r) {
			return false
		}
	}
	return true
}

// AppName checks the app name shown in the header, the login page and the
// browser tab, and returns it trimmed: 1-40 characters of plain text.
func AppName(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" || utf8.RuneCountInString(s) > MaxAppName {
		return "", fmt.Errorf("name must be 1-%d characters", MaxAppName)
	}
	if !brandingTextOK(s, false) {
		return "", errors.New("name must not contain control, formatting or direction characters")
	}
	return s, nil
}

// LoginBanner checks the login-page banner and returns it with "\r\n"
// turned into "\n" and outer blank space trimmed: 0-500 characters, at most
// 10 lines, plain text (shown as text, never as HTML).
func LoginBanner(s string) (string, error) {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) > MaxLoginBanner {
		return "", fmt.Errorf("banner must be at most %d characters", MaxLoginBanner)
	}
	if strings.Count(s, "\n")+1 > MaxBannerLines {
		return "", fmt.Errorf("banner must be at most %d lines", MaxBannerLines)
	}
	if !brandingTextOK(s, true) {
		return "", errors.New("banner must not contain control, formatting or direction characters")
	}
	return s, nil
}

// AccentColor checks the accent colour: "" (built-in) or "#rrggbb", returned
// lowercase.
func AccentColor(s string) (string, error) {
	if s == "" {
		return "", nil
	}
	if !reAccentColor.MatchString(s) {
		return "", errors.New("colour must look like #015ad0")
	}
	return strings.ToLower(s), nil
}
