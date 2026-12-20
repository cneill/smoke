package plan

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	smokefs "github.com/cneill/smoke/pkg/fs"
)

type Manager struct {
	IsWriting   bool
	writer      io.Writer
	writerMutex sync.Mutex
	metadata    Metadata

	items         []*ItemUnion
	completed     map[string]CompletionStatus // completed contains the Item's ID and its current (final) status
	updated       map[string]int              // updated contains the ID and the index of the latest updated version
	itemMutex     sync.RWMutex
	metadataMutex sync.RWMutex
}

func NewManager(writer io.Writer) *Manager {
	return &Manager{
		IsWriting:   true,
		writer:      writer,
		writerMutex: sync.Mutex{},

		items:     []*ItemUnion{},
		completed: map[string]CompletionStatus{},
		updated:   map[string]int{},
		itemMutex: sync.RWMutex{},
	}
}

// ManagerFromMetadata manages the file system aspects of loading/creating a new plan file. metadata.LogPath must be absolute.
func ManagerFromMetadata(metadata Metadata) (*Manager, error) {
	var manager *Manager

	if !filepath.IsAbs(metadata.LogPath) {
		return nil, fmt.Errorf("plan file %q is not an absolute path", metadata.LogPath)
	}

	_, statErr := os.Stat(metadata.LogPath)
	switch {
	case statErr != nil && !errors.Is(statErr, fs.ErrNotExist):
		return nil, fmt.Errorf("error opening existing plan file %q: %w", metadata.LogPath, statErr)
	case errors.Is(statErr, fs.ErrNotExist):
		planFile, openErr := os.OpenFile(metadata.LogPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
		if openErr != nil {
			return nil, fmt.Errorf("failed to create plan file %q: %w", metadata.LogPath, openErr)
		}

		slog.Debug("created new plan file", "path", metadata.LogPath)

		manager = NewManager(planFile)
		manager.metadata = metadata
	default:
		planFile, openErr := os.OpenFile(metadata.LogPath, os.O_APPEND|os.O_RDWR, 0o644)
		if openErr != nil {
			return nil, fmt.Errorf("failed to open plan file %q: %w", metadata.LogPath, openErr)
		}

		fromReader, readErr := ManagerFromReader(planFile)
		if readErr != nil {
			return nil, fmt.Errorf("failed to read existing plan file: %w", readErr)
		}

		slog.Debug("opened and parsed existing plan file", "path", metadata.LogPath)

		manager = fromReader
		manager.metadata = metadata
	}

	return manager, nil
}

func LazyManagerFromMetadata(metadata Metadata) (*Manager, error) {
	if !filepath.IsAbs(metadata.LogPath) {
		return nil, fmt.Errorf("plan file %q is not an absolute path", metadata.LogPath)
	}

	if _, err := os.Stat(metadata.LogPath); err == nil {
		manager, err := ManagerFromMetadata(metadata)
		if err != nil {
			return nil, err
		}

		return manager, nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("error checking plan file %q: %w", metadata.LogPath, err)
	}

	manager := NewManager(nil)
	manager.metadata = metadata

	return manager, nil
}

// ManagerFromReader takes an [io.ReadWriter] and creates a Manager from its existing contents, then returns it ready
// for writing.
func ManagerFromReader(reader io.ReadWriter) (*Manager, error) {
	manager := NewManager(reader)
	manager.IsWriting = false

	scanner := bufio.NewScanner(reader)
	itemNumber := 1

	for scanner.Scan() {
		contents := scanner.Bytes()
		item := &ItemUnion{}

		// Skip empty lines
		if len(bytes.TrimSpace(contents)) == 0 {
			continue
		}

		if err := json.Unmarshal(contents, item); err != nil {
			return nil, fmt.Errorf("failed to parse item number %d: %w", itemNumber, err)
		}

		if err := manager.HandleItem(item); err != nil {
			return nil, fmt.Errorf("failed to handle item number %d: %w", itemNumber, err)
		}

		itemNumber++
	}

	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("failed to read log: %w", err)
	}

	manager.IsWriting = true

	return manager, nil
}

func (m *Manager) HandleItem(item *ItemUnion) error {
	operation := item.Operation()

	switch operation { //nolint:exhaustive
	case OperationAdd:
		return m.AddItem(item)
	case OperationUpdate:
		return m.UpdateItem(item)
	}

	return fmt.Errorf("unknown or empty item operation: %q", operation)
}

func (m *Manager) AddItem(item *ItemUnion) error {
	if err := item.OK(); err != nil {
		return err
	}

	if op := item.Operation(); op != OperationAdd {
		return fmt.Errorf("expecting %q operation, got %q", OperationAdd, op)
	}

	if err := m.validateItemRefs(item); err != nil {
		return err
	}

	if err := m.validateItemIDUnused(item); err != nil {
		return err
	}

	m.itemMutex.Lock()

	m.items = append(m.items, item)

	// Mark previous items complete
	if item.Type() == ItemTypeCompletion {
		for _, taskID := range item.CompletionItem.TaskIDs {
			if _, ok := m.completed[taskID]; ok {
				slog.Warn("completed task marked complete again", "id", taskID)
			}

			m.completed[taskID] = item.CompletionItem.Status
		}
	}

	m.itemMutex.Unlock()

	if err := m.writeItems(item); err != nil {
		return err
	}

	return nil
}

func (m *Manager) UpdateItem(item *ItemUnion) error {
	if err := item.OK(); err != nil {
		return err
	}

	if op := item.Operation(); op != OperationUpdate {
		return fmt.Errorf("expecting %q operation, got %q", OperationUpdate, op)
	}

	if item.Type() == ItemTypeCompletion {
		return fmt.Errorf("can't update completion items; add a new completion instead")
	}

	if err := m.validateItemRefs(item); err != nil {
		return err
	}

	existing := m.GetItemByID(item.ID())
	if existing == nil {
		return fmt.Errorf("ID %q does not exist", item.ID())
	}

	if existing.Type() != item.Type() {
		return fmt.Errorf("ID %q is a %s item, not a %s item", item.ID(), existing.Type(), item.Type())
	}

	m.itemMutex.Lock()
	defer m.itemMutex.Unlock()

	m.items = append(m.items, item)
	m.updated[item.ID()] = len(m.items) - 1

	if err := m.writeItems(item); err != nil {
		return err
	}

	return nil
}

// AllItems returns a copy of the slice of all items currently in the plan.
func (m *Manager) AllItems() []*ItemUnion {
	m.itemMutex.RLock()
	defer m.itemMutex.RUnlock()

	return slices.Clone(m.items)
}

// Completed returns a copy of the map of all tasks marked completed. These may have been partial / failed completions.
func (m *Manager) Completed() map[string]CompletionStatus {
	m.itemMutex.RLock()
	defer m.itemMutex.RUnlock()

	return maps.Clone(m.completed)
}

// ValidateItems reports whether all items could be applied in order, without modifying the plan. Items that
// reference IDs defined by earlier items in the same batch are considered valid.
func (m *Manager) ValidateItems(items []*ItemUnion) error {
	m.itemMutex.RLock()
	defer m.itemMutex.RUnlock()

	_, err := m.simulateItemsLocked(items)

	return err
}

// ApplyItems atomically validates and applies all items in order. If any item is invalid, no items are applied.
func (m *Manager) ApplyItems(items []*ItemUnion) error {
	m.itemMutex.Lock()
	defer m.itemMutex.Unlock()

	shadow, err := m.simulateItemsLocked(items)
	if err != nil {
		return err
	}

	if err := m.writeItems(items...); err != nil {
		return err
	}

	m.items = shadow.items
	m.completed = shadow.completed
	m.updated = shadow.updated

	return nil
}

func (m *Manager) GetItemByID(searchID string) *ItemUnion {
	m.itemMutex.RLock()
	defer m.itemMutex.RUnlock()

	for idx, item := range m.items {
		if item.ID() == searchID {
			// skip old versions if this item has been updated by a subsequent item
			if latestIdx := m.latestIdx(item.ID()); latestIdx > idx {
				continue
			}

			return item
		}
	}

	return nil
}

// GetPendingTasks returns all tasks that are not marked completed (success or obsolete).
// Tasks marked failed or partial remain pending. Yields the latest version of each task, in first-add order.
func (m *Manager) GetPendingTasks() []*TaskItem {
	m.itemMutex.RLock()
	defer m.itemMutex.RUnlock()

	pending := []*TaskItem{}

	for _, item := range m.orderedLatestItemsLocked() {
		if item.Type() != ItemTypeTask {
			continue
		}

		// skip tasks completed with a terminal status (success or obsolete)
		if status, exists := m.completed[item.TaskItem.ID]; exists && isTerminalStatus(status) {
			continue
		}

		pending = append(pending, item.TaskItem)
	}

	return pending
}

// GetLatestCompletionFor returns the most recent CompletionItem that includes taskID, or nil if none exists.
func (m *Manager) GetLatestCompletionFor(taskID string) *CompletionItem {
	m.itemMutex.RLock()
	defer m.itemMutex.RUnlock()

	for _, item := range slices.Backward(m.items) {
		if item.Type() != ItemTypeCompletion {
			continue
		}

		if slices.Contains(item.CompletionItem.TaskIDs, taskID) {
			return item.CompletionItem
		}
	}

	return nil
}

func isTerminalStatus(status CompletionStatus) bool {
	return status == CompletionStatusSuccess || status == CompletionStatusObsolete
}

// CompletionAttempts returns all CompletionItems that include taskID, in the order they were added.
func (m *Manager) CompletionAttempts(taskID string) []*CompletionItem {
	m.itemMutex.RLock()
	defer m.itemMutex.RUnlock()

	attempts := []*CompletionItem{}

	for _, item := range m.items {
		if item.Type() != ItemTypeCompletion {
			continue
		}

		if slices.Contains(item.CompletionItem.TaskIDs, taskID) {
			attempts = append(attempts, item.CompletionItem)
		}
	}

	return attempts
}

// GetContextFor searches all ContextItems and returns the ones with owners matching 'searchID', in first-add order.
func (m *Manager) GetContextFor(searchID string) []*ContextItem {
	m.itemMutex.RLock()
	defer m.itemMutex.RUnlock()

	allContext := []*ContextItem{}

	for _, item := range m.orderedLatestItemsLocked() {
		if item.Type() != ItemTypeContext {
			continue
		}

		if slices.Contains(item.ContextItem.Owners, searchID) {
			allContext = append(allContext, item.ContextItem)
		}
	}

	return allContext
}

// GetChildrenFor returns the latest version of each task whose parent is searchID, in first-add order.
func (m *Manager) GetChildrenFor(searchID string) []*TaskItem {
	m.itemMutex.RLock()
	defer m.itemMutex.RUnlock()

	children := []*TaskItem{}

	for _, item := range m.orderedLatestItemsLocked() {
		if item.TaskItem == nil {
			continue
		}

		if item.TaskItem.Parent == searchID {
			children = append(children, item.TaskItem)
		}
	}

	return children
}

func (m *Manager) Teardown() error {
	m.writerMutex.Lock()
	defer m.writerMutex.Unlock()

	m.IsWriting = false

	if m.writer != nil {
		if closer, ok := m.writer.(io.WriteCloser); ok {
			if err := closer.Close(); err != nil {
				return fmt.Errorf("failed to close plan manager writer: %w", err)
			}
		}
	}

	return nil
}

// Metadata returns a copy of the plan's metadata.
func (m *Manager) Metadata() Metadata {
	m.metadataMutex.RLock()
	defer m.metadataMutex.RUnlock()

	return m.metadata
}

// ValidateMetadata reports whether applying update to the plan's metadata would leave it valid, without modifying the
// plan. A plan must always end up with a name, so an unnamed plan can't be validated without setting a name.
func (m *Manager) ValidateMetadata(update MetadataUpdate) error {
	return m.Metadata().WithUpdate(update).OK()
}

// UpdateMetadata validates and applies a partial metadata update, then persists the metadata file. A zero update is a
// no-op. In-memory managers (no plan log path) only update their in-memory metadata.
func (m *Manager) UpdateMetadata(update MetadataUpdate) error {
	if update.IsZero() {
		return nil
	}

	m.metadataMutex.Lock()
	defer m.metadataMutex.Unlock()

	updated := m.metadata.WithUpdate(update)
	if err := updated.OK(); err != nil {
		return err
	}

	if err := m.writeMetadata(updated); err != nil {
		return fmt.Errorf("failed to write plan metadata: %w", err)
	}

	m.metadata = updated

	return nil
}

// completedTasks returns the latest version of each task with a terminal completion status, in first-add order.
func (m *Manager) completedTasks() []*TaskItem {
	m.itemMutex.RLock()
	defer m.itemMutex.RUnlock()

	completed := []*TaskItem{}

	for _, item := range m.orderedLatestItemsLocked() {
		if item.Type() != ItemTypeTask {
			continue
		}

		if status, exists := m.completed[item.ID()]; !exists || !isTerminalStatus(status) {
			continue
		}

		completed = append(completed, item.TaskItem)
	}

	return completed
}

func (m *Manager) simulateItemsLocked(items []*ItemUnion) (*Manager, error) {
	shadow := &Manager{
		IsWriting: false,
		items:     slices.Clone(m.items),
		completed: maps.Clone(m.completed),
		updated:   maps.Clone(m.updated),
	}

	for idx, item := range items {
		if err := shadow.HandleItem(item); err != nil {
			return nil, fmt.Errorf("%s: %w", batchItemLabel(idx, item), err)
		}
	}

	return shadow, nil
}

func batchItemLabel(idx int, item *ItemUnion) string {
	if item != nil {
		itemType := item.Type()
		itemID := item.ID()

		if itemType != ItemTypeUnknown && itemID != "" {
			return fmt.Sprintf("%s %q", itemType, itemID)
		}
	}

	return fmt.Sprintf("item at index %d", idx)
}

func (m *Manager) latestIdx(id string) int {
	// Assumes item mutex is already locked.
	if latestIdx, ok := m.updated[id]; ok {
		return latestIdx
	}

	for idx, item := range m.items {
		if item.ID() == id {
			return idx
		}
	}

	return -1
}

// orderedLatestItemsLocked yields the latest version of each item, in the order the items were first added.
func (m *Manager) orderedLatestItemsLocked() []*ItemUnion {
	// Assumes item mutex is already locked.
	ordered := make([]*ItemUnion, 0, len(m.items))
	seen := make(map[string]struct{}, len(m.items))

	for _, item := range m.items {
		id := item.ID()

		if _, ok := seen[id]; ok {
			continue
		}

		seen[id] = struct{}{}

		if latestIdx := m.latestIdx(id); latestIdx >= 0 {
			ordered = append(ordered, m.items[latestIdx])
		}
	}

	return ordered
}

// itemTimestamps returns the time the item was first added, the time of its latest version, and whether the item has
// been revised since it was added. All times are zero if the item doesn't exist.
func (m *Manager) itemTimestamps(id string) (time.Time, time.Time, bool) {
	m.itemMutex.RLock()
	defer m.itemMutex.RUnlock()

	firstIdx := -1

	for idx, item := range m.items {
		if item.ID() == id {
			firstIdx = idx

			break
		}
	}

	if firstIdx < 0 {
		return time.Time{}, time.Time{}, false
	}

	latestIdx := max(m.latestIdx(id), firstIdx)

	return m.items[firstIdx].Time(), m.items[latestIdx].Time(), latestIdx != firstIdx
}

// validateItemIDUnused ensures that the ID of a new item isn't taken by any existing item: task and context IDs share
// a single namespace. Orphaned context items (no owners) still hold their ID, but its content can be replaced with an
// update.
func (m *Manager) validateItemIDUnused(item *ItemUnion) error {
	existing := m.GetItemByID(item.ID())

	switch {
	case existing == nil:
		return nil
	case existing.Type() == ItemTypeContext && len(existing.ContextItem.Owners) == 0:
		return fmt.Errorf(
			"ID %q is already used by a context item with no owners (update it to reuse the ID)", item.ID(),
		)
	default:
		return fmt.Errorf("ID %q is already used by a %s item", item.ID(), existing.Type())
	}
}

// validateItemRefs ensures that the parent, dependency, and owner references declared on an item point at existing
// items of the right type.
func (m *Manager) validateItemRefs(item *ItemUnion) error {
	switch item.Type() { //nolint:exhaustive
	case ItemTypeContext:
		if err := m.validateContextItem(item.ContextItem); err != nil {
			return fmt.Errorf("failed to validate context item: %w", err)
		}
	case ItemTypeTask:
		if err := m.validateTaskItem(item.TaskItem); err != nil {
			return fmt.Errorf("failed to validate task item: %w", err)
		}
	default:
	}

	return nil
}

func (m *Manager) isTaskObsolete(id string) bool {
	m.itemMutex.RLock()
	defer m.itemMutex.RUnlock()

	return m.completed[id] == CompletionStatusObsolete
}

// validateContextItem ensures that all owners declared on a ContextItem are existing, non-obsolete tasks.
func (m *Manager) validateContextItem(item *ContextItem) error {
	missingOwnerIDs := []string{}

	for _, ownerID := range item.Owners {
		owner := m.GetItemByID(ownerID)
		if owner == nil {
			missingOwnerIDs = append(missingOwnerIDs, ownerID)

			continue
		}

		if owner.Type() != ItemTypeTask {
			return fmt.Errorf("owner ID %q belongs to a %s item, not a task", ownerID, owner.Type())
		}

		if m.isTaskObsolete(ownerID) {
			return fmt.Errorf("owner ID %q is an obsolete task", ownerID)
		}
	}

	if len(missingOwnerIDs) > 0 {
		return fmt.Errorf("unknown owner IDs: %s", strings.Join(missingOwnerIDs, ", "))
	}

	return nil
}

// validateTaskItem ensures that the parent and dependency references declared on a TaskItem point at existing tasks
// and that the task doesn't reference itself or create a parent cycle.
func (m *Manager) validateTaskItem(item *TaskItem) error {
	if err := m.validateTaskParent(item); err != nil {
		return err
	}

	return m.validateTaskDependencies(item)
}

// validateTaskParent ensures that the parent declared on a TaskItem is an existing, non-obsolete task and that setting
// it wouldn't make the task an ancestor of itself. An empty parent is always valid (no parent).
func (m *Manager) validateTaskParent(item *TaskItem) error {
	if item.Parent == "" {
		return nil
	}

	if item.Parent == item.ID {
		return fmt.Errorf("task %q can't be its own parent", item.ID)
	}

	parent := m.GetItemByID(item.Parent)
	if parent == nil {
		return fmt.Errorf("unknown parent ID: %s", item.Parent)
	}

	if parent.Type() != ItemTypeTask {
		return fmt.Errorf("parent ID %q belongs to a %s item, not a task", item.Parent, parent.Type())
	}

	if m.isTaskObsolete(item.Parent) {
		return fmt.Errorf("parent ID %q is an obsolete task", item.Parent)
	}

	for ancestor := parent; ancestor != nil; ancestor = m.GetItemByID(ancestor.TaskItem.Parent) {
		if ancestor.Type() != ItemTypeTask {
			break
		}

		if ancestor.ID() == item.ID {
			return fmt.Errorf("parent ID %q would create a cycle with task %q", item.Parent, item.ID)
		}
	}

	return nil
}

// validateTaskDependencies ensures that we have matching, non-obsolete tasks for the dependencies declared on a
// TaskItem and that the task doesn't depend on itself or create a dependency cycle.
func (m *Manager) validateTaskDependencies(item *TaskItem) error {
	missingDependencyIDs := []string{}

	for _, dependencyID := range item.Dependencies {
		if dependencyID == item.ID {
			return fmt.Errorf("task %q can't depend on itself", item.ID)
		}

		dependency := m.GetItemByID(dependencyID)
		if dependency == nil {
			missingDependencyIDs = append(missingDependencyIDs, dependencyID)

			continue
		}

		if dependency.Type() != ItemTypeTask {
			return fmt.Errorf("dependency ID %q belongs to a %s item, not a task", dependencyID, dependency.Type())
		}

		if m.isTaskObsolete(dependencyID) {
			return fmt.Errorf("dependency ID %q is an obsolete task", dependencyID)
		}

		if m.dependsOn(dependencyID, item.ID) {
			return fmt.Errorf("dependency ID %q would create a cycle with task %q", dependencyID, item.ID)
		}
	}

	if len(missingDependencyIDs) > 0 {
		return fmt.Errorf("unknown dependency IDs: %s", strings.Join(missingDependencyIDs, ", "))
	}

	return nil
}

// dependsOn reports whether taskID transitively depends on targetID. The visited set makes this terminate even if the
// existing plan already contains a dependency cycle.
func (m *Manager) dependsOn(taskID, targetID string) bool {
	visited := map[string]struct{}{}
	stack := []string{taskID}

	for len(stack) > 0 {
		current := stack[len(stack)-1]
		stack = stack[:len(stack)-1]

		if _, ok := visited[current]; ok {
			continue
		}

		visited[current] = struct{}{}

		if current == targetID {
			return true
		}

		item := m.GetItemByID(current)
		if item == nil || item.TaskItem == nil {
			continue
		}

		stack = append(stack, item.TaskItem.Dependencies...)
	}

	return false
}

func (m *Manager) writeItems(items ...*ItemUnion) error {
	if !m.IsWriting || len(items) == 0 {
		// if we're e.g. loading an existing log with ManagerFromReader, don't write the same items again
		return nil
	}

	var buf bytes.Buffer

	for _, item := range items {
		marshalled, err := json.Marshal(item)
		if err != nil {
			return fmt.Errorf("failed to marshal item to JSON: %w", err)
		}

		buf.Write(marshalled)
		buf.WriteByte('\n')
	}

	m.writerMutex.Lock()
	defer m.writerMutex.Unlock()

	if err := m.ensureWriterLocked(); err != nil {
		return err
	}

	if _, err := m.writer.Write(buf.Bytes()); err != nil {
		return fmt.Errorf("failed to write item JSON: %w", err)
	}

	return nil
}

func (m *Manager) ensureWriterLocked() error {
	if m.writer != nil {
		return nil
	}

	metadata := m.Metadata()

	if metadata.LogPath == "" {
		return fmt.Errorf("plan manager has no writer or path")
	}

	if err := os.MkdirAll(filepath.Dir(metadata.LogPath), 0o755); err != nil {
		return fmt.Errorf("failed to create plan directory for %q: %w", metadata.LogPath, err)
	}

	planFile, err := os.OpenFile(metadata.LogPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return fmt.Errorf("failed to create plan file %q: %w", metadata.LogPath, err)
	}

	m.writer = planFile

	if err := m.writeMetadata(metadata); err != nil {
		return fmt.Errorf("failed to write plan metadata: %w", err)
	}

	return nil
}

// writeMetadata writes the plan's metadata file. It is a no-op for in-memory managers, which have no log path.
func (m *Manager) writeMetadata(metadata Metadata) error {
	if metadata.LogPath == "" {
		return nil
	}

	path := metadata.FilePath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("failed to create plan bucket %q: %w", filepath.Dir(path), err)
	}

	data, err := json.MarshalIndent(metadata, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to marshal plan metadata: %w", err)
	}

	data = append(data, '\n')

	if err := smokefs.AtomicWrite(path, data, 0o644); err != nil {
		return fmt.Errorf("failed to write plan metadata %q: %w", path, err)
	}

	return nil
}
