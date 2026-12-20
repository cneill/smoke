package plan

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/cneill/smoke/pkg/config"
	"github.com/cneill/smoke/pkg/fs"
)

const (
	metadataVersion = 1
	metadataSuffix  = ".meta.json"

	MaxNameLength        = 64
	MaxDescriptionLength = 256
)

type Metadata struct {
	Version     int       `json:"version"`
	ProjectPath string    `json:"project_path"`
	ProjectSlug string    `json:"project_slug"`
	ProjectHash string    `json:"project_hash"`
	BucketName  string    `json:"bucket_name"`
	BucketPath  string    `json:"bucket_path"`
	SessionName string    `json:"session_name"`
	PlanID      string    `json:"plan_id"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	LogPath     string    `json:"log_path"`
	CreatedAt   time.Time `json:"created_at"`
	LastUsedAt  time.Time `json:"last_used_at"`
}

func (m Metadata) FilePath() string {
	return filepath.Join(filepath.Dir(m.LogPath), m.PlanID+metadataSuffix)
}

func (m Metadata) SortTime() time.Time {
	if !m.LastUsedAt.IsZero() {
		return m.LastUsedAt
	}

	return m.CreatedAt
}

func (m Metadata) DisplayName() string {
	if m.Name != "" {
		return m.Name
	}

	return fmt.Sprintf("%s (%s)", m.PlanID, m.sessionAndTime())
}

// Details returns a single-line summary of the plan's ID, session, and sort time.
func (m Metadata) Details() string {
	return fmt.Sprintf("%s, %s", m.PlanID, m.sessionAndTime())
}

func (m Metadata) sessionAndTime() string {
	return fmt.Sprintf("%s, %s", m.SessionName, m.SortTime().Local().Format(time.DateTime)) //nolint:gosmopolitan
}

type Store struct {
	Bucket fs.ProjectBucket
}

func NewStore(projectPath string) (*Store, error) {
	plansDir, err := config.GetPlansDirPath()
	if err != nil {
		return nil, fmt.Errorf("failed to get plans directory: %w", err)
	}

	bucket, err := fs.NewProjectBucket(plansDir, projectPath)
	if err != nil {
		return nil, fmt.Errorf("project plan directory error: %w", err)
	}

	return &Store{
		Bucket: bucket,
	}, nil
}

func (s *Store) NewLazyManager(sessionName, planID string) (*Manager, Metadata, error) {
	if planID == "" {
		planID = fs.NewSessionID(sessionName)
	}

	metadata := s.newMetadata(sessionName, planID)

	manager, err := LazyManagerFromMetadata(metadata)
	if err != nil {
		return nil, Metadata{}, err
	}

	return manager, metadata, nil
}

func (s *Store) Open(planID string) (*Manager, Metadata, error) {
	metadata, err := s.ReadMetadata(planID)
	if err != nil {
		return nil, Metadata{}, err
	}

	if metadata.ProjectPath != s.Bucket.ProjectPath {
		return nil, Metadata{}, fmt.Errorf("plan %q belongs to different project %q", planID, metadata.ProjectPath)
	}

	metadata.LastUsedAt = time.Now().UTC()

	manager, err := ManagerFromMetadata(metadata)
	if err != nil {
		return nil, Metadata{}, err
	}

	if err := s.WriteMetadata(metadata); err != nil {
		return nil, Metadata{}, err
	}

	return manager, metadata, nil
}

func (s *Store) List() ([]Metadata, error) {
	entries, err := os.ReadDir(s.Bucket.Path())
	if err != nil {
		if os.IsNotExist(err) {
			return []Metadata{}, nil
		}

		return nil, fmt.Errorf("failed to list plan bucket %q: %w", s.Bucket.Path(), err)
	}

	plans := []Metadata{}

	for _, entry := range entries {
		metadata, ok, err := s.metadataFromEntry(entry)
		if err != nil {
			return nil, err
		}

		if ok {
			plans = append(plans, metadata)
		}
	}

	slices.SortFunc(plans, func(a, b Metadata) int {
		return b.SortTime().Compare(a.SortTime())
	})

	return plans, nil
}

func (s *Store) ReadMetadata(planID string) (Metadata, error) {
	path := s.Bucket.FilePath(planID + metadataSuffix)

	data, err := os.ReadFile(path)
	if err != nil {
		return Metadata{}, fmt.Errorf("failed to read plan metadata %q: %w", path, err)
	}

	var metadata Metadata
	if err := json.Unmarshal(data, &metadata); err != nil {
		return Metadata{}, fmt.Errorf("failed to parse plan metadata %q: %w", path, err)
	}

	return metadata, nil
}

func (s *Store) WriteMetadata(metadata Metadata) error {
	if err := os.MkdirAll(s.Bucket.Path(), 0o755); err != nil {
		return fmt.Errorf("failed to create plan bucket %q: %w", s.Bucket.Path(), err)
	}

	data, err := json.MarshalIndent(metadata, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to marshal plan metadata: %w", err)
	}

	data = append(data, '\n')
	path := s.Bucket.FilePath(metadata.PlanID + metadataSuffix)

	if err := fs.AtomicWrite(path, data, 0o644); err != nil {
		return fmt.Errorf("failed to write plan metadata %q: %w", path, err)
	}

	return nil
}

func (s *Store) metadataFromEntry(entry os.DirEntry) (Metadata, bool, error) {
	if entry.IsDir() || !strings.HasSuffix(entry.Name(), metadataSuffix) {
		return Metadata{}, false, nil
	}

	data, err := os.ReadFile(filepath.Join(s.Bucket.Path(), entry.Name()))
	if err != nil {
		return Metadata{}, false, fmt.Errorf("failed to read plan metadata %q: %w", entry.Name(), err)
	}

	var metadata Metadata
	if err := json.Unmarshal(data, &metadata); err != nil {
		return Metadata{}, false, fmt.Errorf("failed to parse plan metadata %q: %w", entry.Name(), err)
	}

	if metadata.ProjectPath != s.Bucket.ProjectPath {
		return Metadata{}, false, nil
	}

	if stat, err := os.Stat(metadata.LogPath); err == nil && metadata.LastUsedAt.IsZero() {
		metadata.LastUsedAt = stat.ModTime()
	}

	return metadata, true, nil
}

func (s *Store) newMetadata(sessionName, planID string) Metadata {
	now := time.Now().UTC()

	return Metadata{
		Version:     metadataVersion,
		ProjectPath: s.Bucket.ProjectPath,
		ProjectSlug: s.Bucket.Slug(),
		ProjectHash: s.Bucket.Hash(),
		BucketName:  s.Bucket.Name(),
		BucketPath:  s.Bucket.Path(),
		SessionName: sessionName,
		PlanID:      planID,
		LogPath:     s.Bucket.FilePath(planID + ".jsonl"),
		CreatedAt:   now,
		LastUsedAt:  now,
	}
}
