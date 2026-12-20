package plan

import (
	"fmt"
	"slices"
	"strings"
)

type ContextType string

const (
	ContextTypeUnknown    ContextType = ""
	ContextTypeCode       ContextType = "code"
	ContextTypeDecision   ContextType = "decision"
	ContextTypeReference  ContextType = "reference"
	ContextTypeConstraint ContextType = "constraint"
	ContextTypeConvention ContextType = "convention"
)

func allContextTypes() []ContextType {
	return []ContextType{
		ContextTypeCode, ContextTypeDecision, ContextTypeReference, ContextTypeConstraint, ContextTypeConvention,
	}
}

type ContextItem struct {
	*BaseItem

	ContextType ContextType `json:"context_type"`
	Content     string      `json:"content"`
	Owners      []string    `json:"owners"`
}

func NewContextItem(contextType ContextType, content string, operation Operation) *ContextItem {
	return &ContextItem{
		BaseItem: NewBaseItem(ItemTypeContext, operation),

		ContextType: contextType,
		Content:     content,
		Owners:      []string{},
	}
}

func (c *ContextItem) OK() error {
	if c == nil {
		return fmt.Errorf("context item is empty")
	}

	if err := c.BaseItem.OK(); err != nil {
		return err
	}

	switch {
	case c.ItemType != ItemTypeContext:
		return fmt.Errorf("mismatched item type: expecting %q, got %q", ItemTypeContext, c.ItemType)
	case !slices.Contains(allContextTypes(), c.ContextType):
		return fmt.Errorf("%w: %q", ErrUnknownContextType, c.ContextType)
	case c.Content == "":
		return fmt.Errorf("missing content")
	case len(c.Owners) == 0 && c.Operation == OperationAdd:
		return fmt.Errorf("missing owner IDs")
	}

	if duplicates := duplicateIDs(c.Owners); len(duplicates) > 0 {
		return fmt.Errorf("duplicate owner IDs: %s", strings.Join(duplicates, ", "))
	}

	return nil
}

func (c *ContextItem) SetID(id string) *ContextItem {
	c.ID = id
	return c
}

func (c *ContextItem) SetOwners(ownerIDs ...string) *ContextItem {
	c.Owners = ownerIDs
	return c
}

func (c *ContextItem) ToUnion() *ItemUnion {
	return &ItemUnion{ContextItem: c}
}
