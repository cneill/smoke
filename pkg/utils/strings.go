package utils

import (
	"strings"

	"golang.org/x/text/cases"
	"golang.org/x/text/language"
)

// ToStrings takes a slice of string-like types and returns a slice of strings.
func ToStrings[T ~string](input ...T) []string {
	result := make([]string, len(input))
	for i, stringLike := range input {
		result[i] = string(stringLike)
	}

	return result
}

// TitleCase is somehow "better" than the deprecated [strings.Title]. Also handles ~strings.
func TitleCase[T ~string](input T) string {
	return cases.Title(language.English).String(string(input))
}

func TrimmedNonEmpty[T ~string](values []T) []T {
	if len(values) == 0 {
		return nil
	}

	result := make([]T, 0, len(values))
	for _, value := range values {
		if trimmed := strings.TrimSpace(string(value)); trimmed != "" {
			result = append(result, T(trimmed))
		}
	}

	if len(result) == 0 {
		return nil
	}

	return result
}
