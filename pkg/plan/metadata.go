package plan

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// NormalizeMetadataText trims outer whitespace and collapses every internal whitespace run (including newlines and
// tabs) to a single space, so that plan names and descriptions are always single-line text.
func NormalizeMetadataText(text string) string {
	return strings.Join(strings.Fields(text), " ")
}

// MetadataUpdate is a partial update to a plan's metadata. A nil field means "leave unchanged"; a non-nil field
// replaces the current value (an empty name is rejected, an empty description clears it).
type MetadataUpdate struct {
	Name        *string
	Description *string
}

// IsZero reports whether the update would leave all metadata fields unchanged.
func (u MetadataUpdate) IsZero() bool {
	return u.Name == nil && u.Description == nil
}

// Normalized returns a copy of the update with its text fields normalized. Unset fields stay nil.
func (u MetadataUpdate) Normalized() MetadataUpdate {
	normalized := MetadataUpdate{}

	if u.Name != nil {
		name := NormalizeMetadataText(*u.Name)
		normalized.Name = &name
	}

	if u.Description != nil {
		description := NormalizeMetadataText(*u.Description)
		normalized.Description = &description
	}

	return normalized
}

// WithUpdate returns a copy of the metadata with the normalized update applied.
func (m Metadata) WithUpdate(update MetadataUpdate) Metadata {
	normalized := update.Normalized()

	if normalized.Name != nil {
		m.Name = *normalized.Name
	}

	if normalized.Description != nil {
		m.Description = *normalized.Description
	}

	return m
}

// OK validates the metadata without mutating it. A plan must have a name of 1 to MaxNameLength runes and may have a
// description of 0 to MaxDescriptionLength runes.
func (m Metadata) OK() error {
	nameLength := utf8.RuneCountInString(m.Name)
	if nameLength == 0 {
		return fmt.Errorf("plan name is required")
	}

	if nameLength > MaxNameLength {
		return fmt.Errorf("plan name is %d characters, max is %d", nameLength, MaxNameLength)
	}

	descriptionLength := utf8.RuneCountInString(m.Description)
	if descriptionLength > MaxDescriptionLength {
		return fmt.Errorf("plan description is %d characters, max is %d", descriptionLength, MaxDescriptionLength)
	}

	return nil
}
