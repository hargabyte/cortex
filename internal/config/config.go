package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"gopkg.in/yaml.v3"
)

// ConfigFileName is the name of the cx configuration file
const ConfigFileName = "config.yaml"

// ConfigDirName is the name of the cx configuration directory
const ConfigDirName = ".cx"

// Config holds all cx configuration
type Config struct {
	Storage StorageConfig `yaml:"storage"`
	Scan    ScanConfig    `yaml:"scan"`
	Metrics MetricsConfig `yaml:"metrics"`
	Output  OutputConfig  `yaml:"output"`
	Guard   GuardConfig   `yaml:"guard"`
}

// StorageConfig holds configuration for the storage backend
type StorageConfig struct {
	Backend string `yaml:"backend"` // "dolt" (default) - the storage backend to use
}

// GuardConfig holds configuration for the pre-commit guard
type GuardConfig struct {
	FailOnCoverageRegression bool    `yaml:"fail_on_coverage_regression"`
	MinCoverageForKeystones  float64 `yaml:"min_coverage_for_keystones"`
	FailOnWarnings           bool    `yaml:"fail_on_warnings"`
}

// ScanConfig holds configuration for code scanning
type ScanConfig struct {
	Languages []string `yaml:"languages"`
	Exclude   []string `yaml:"exclude"`
}

// MetricsConfig holds configuration for graph metrics computation
type MetricsConfig struct {
	PageRankDamping     float64 `yaml:"pagerank_damping"`
	PageRankIterations  int     `yaml:"pagerank_iterations"`
	KeystoneThreshold   float64 `yaml:"keystone_threshold"`
	BottleneckThreshold float64 `yaml:"bottleneck_threshold"`
}

// OutputConfig holds configuration for output formatting
type OutputConfig struct {
	DefaultDensity string `yaml:"default_density"`
	DefaultHops    int    `yaml:"default_hops"`
	MaxTokens      int    `yaml:"max_tokens"`
}

// ErrConfigNotFound is returned when no config file can be found
var ErrConfigNotFound = errors.New("config file not found")

// ErrInvalidConfig is returned when config validation fails
var ErrInvalidConfig = errors.New("invalid configuration")

// Load reads config from .cx/config.yaml, falling back to defaults.
// It searches for the config directory starting from workDir and walking up
// the directory tree. If no config is found, returns defaults.
func Load(workDir string) (*Config, error) {
	configDir, err := FindConfigDir(workDir)
	if errors.Is(err, ErrConfigNotFound) {
		return DefaultConfig(), nil
	}
	if err != nil {
		return nil, err
	}

	configPath := filepath.Join(configDir, ConfigFileName)
	return LoadFromPath(configPath)
}

// LoadFromPath reads config from a specific path.
// Merges loaded config with defaults and validates the result.
func LoadFromPath(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return DefaultConfig(), nil
		}
		return nil, fmt.Errorf("reading config file: %w", err)
	}

	loaded := &Config{}
	if err := yaml.Unmarshal(data, loaded); err != nil {
		return nil, fmt.Errorf("parsing config file: %w", err)
	}

	// Merge with defaults
	merged := Merge(loaded, DefaultConfig())

	// Validate the merged config
	if err := Validate(merged); err != nil {
		return nil, err
	}

	return merged, nil
}

// FindConfigDir locates the .cx directory by walking up from startDir.
// Returns the path to the .cx directory if found.
func FindConfigDir(startDir string) (string, error) {
	// Get absolute path
	absDir, err := filepath.Abs(startDir)
	if err != nil {
		return "", fmt.Errorf("resolving path: %w", err)
	}

	home, _ := os.UserHomeDir()
	currentDir := absDir
	for {
		// A user-wide .cx directory is not a fallback index for unrelated projects.
		if homeBoundary(currentDir, absDir, home) {
			return "", ErrConfigNotFound
		}
		configDir := filepath.Join(currentDir, ConfigDirName)
		info, err := os.Stat(configDir)
		if err == nil && info.IsDir() {
			return configDir, nil
		}
		if err != nil && !os.IsNotExist(err) {
			return "", err
		}

		// Never load an unrelated index above a Git repository or linked worktree.
		if _, err := os.Stat(filepath.Join(currentDir, ".git")); err == nil {
			return "", ErrConfigNotFound
		} else if !os.IsNotExist(err) {
			return "", err
		}

		// Move to parent directory
		parentDir := filepath.Dir(currentDir)
		if parentDir == currentDir {
			// Reached root, config not found
			return "", ErrConfigNotFound
		}
		currentDir = parentDir
	}
}

// IndexRoot selects the project for a working directory, respecting nested
// indexes in a monorepo. Otherwise choose the root for an initial scan.
func IndexRoot(start string) (string, error) {
	dir, err := FindConfigDir(start)
	if err == nil {
		return filepath.Dir(dir), nil
	}
	if !errors.Is(err, ErrConfigNotFound) {
		return "", err
	}
	return ProjectRoot(start)
}

func homeBoundary(dir, start, home string) bool {
	if dir == start || home == "" {
		return false
	}
	home = filepath.Clean(home)
	return dir == home || runtime.GOOS == "windows" && strings.EqualFold(dir, home)
}

// ProjectRoot chooses where to put a new index. For a subtree outside Git
// keep the command's working directory when it contains the scan target.
func ProjectRoot(start string) (string, error) {
	start, err := filepath.Abs(start)
	if err != nil {
		return "", err
	}
	if info, err := os.Stat(start); err != nil {
		return "", err
	} else if !info.IsDir() {
		start = filepath.Dir(start)
	}
	var module string
	home, _ := os.UserHomeDir()
	for dir := start; ; dir = filepath.Dir(dir) {
		if homeBoundary(dir, start, home) {
			break
		}
		if module == "" {
			for _, manifest := range []string{"go.mod", "Cargo.toml", "pyproject.toml", "package.json", "pom.xml", "build.gradle"} {
				if info, err := os.Stat(filepath.Join(dir, manifest)); err == nil && info.Mode().IsRegular() {
					module = dir
					break
				}
			}
		}
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
			return dir, nil
		} else if !os.IsNotExist(err) {
			return "", err
		}
		if filepath.Dir(dir) == dir {
			break
		}
	}
	if module != "" {
		return module, nil
	}
	cwd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	if rel, err := filepath.Rel(cwd, start); err == nil && filepath.IsLocal(rel) {
		return cwd, nil
	}
	return start, nil
}

// EnsureConfigDir creates the .cx directory if it doesn't exist.
// Returns the path to the .cx directory.
func EnsureConfigDir(workDir string) (string, error) {
	// Get absolute path
	absDir, err := filepath.Abs(workDir)
	if err != nil {
		return "", fmt.Errorf("resolving path: %w", err)
	}

	configDir := filepath.Join(absDir, ConfigDirName)

	// Check if it already exists
	info, err := os.Stat(configDir)
	if err == nil {
		if info.IsDir() {
			return configDir, nil
		}
		return "", fmt.Errorf("%s exists but is not a directory", configDir)
	}

	// Create the directory
	if err := os.MkdirAll(configDir, 0755); err != nil {
		return "", fmt.Errorf("creating config directory: %w", err)
	}

	return configDir, nil
}

// ValidStorageBackends lists the valid storage backend options
var ValidStorageBackends = []string{"dolt"}

// IsValidStorageBackend checks if the given backend value is valid
func IsValidStorageBackend(backend string) bool {
	for _, valid := range ValidStorageBackends {
		if backend == valid {
			return true
		}
	}
	return false
}

// Validate checks that config values are valid.
// Returns an error if validation fails.
func Validate(cfg *Config) error {
	// Validate storage backend
	if !IsValidStorageBackend(cfg.Storage.Backend) {
		return fmt.Errorf("%w: storage.backend must be one of %v, got %q",
			ErrInvalidConfig, ValidStorageBackends, cfg.Storage.Backend)
	}

	// Validate density
	if !IsValidDensity(cfg.Output.DefaultDensity) {
		return fmt.Errorf("%w: default_density must be one of %v, got %q",
			ErrInvalidConfig, ValidDensities, cfg.Output.DefaultDensity)
	}

	// Validate PageRank damping (should be between 0 and 1)
	if cfg.Metrics.PageRankDamping < 0 || cfg.Metrics.PageRankDamping > 1 {
		return fmt.Errorf("%w: pagerank_damping must be between 0 and 1, got %f",
			ErrInvalidConfig, cfg.Metrics.PageRankDamping)
	}

	// Validate PageRank iterations (should be positive)
	if cfg.Metrics.PageRankIterations <= 0 {
		return fmt.Errorf("%w: pagerank_iterations must be positive, got %d",
			ErrInvalidConfig, cfg.Metrics.PageRankIterations)
	}

	// Validate thresholds (should be between 0 and 1)
	if cfg.Metrics.KeystoneThreshold < 0 || cfg.Metrics.KeystoneThreshold > 1 {
		return fmt.Errorf("%w: keystone_threshold must be between 0 and 1, got %f",
			ErrInvalidConfig, cfg.Metrics.KeystoneThreshold)
	}

	if cfg.Metrics.BottleneckThreshold < 0 || cfg.Metrics.BottleneckThreshold > 1 {
		return fmt.Errorf("%w: bottleneck_threshold must be between 0 and 1, got %f",
			ErrInvalidConfig, cfg.Metrics.BottleneckThreshold)
	}

	// Validate hops (should be non-negative)
	if cfg.Output.DefaultHops < 0 {
		return fmt.Errorf("%w: default_hops must be non-negative, got %d",
			ErrInvalidConfig, cfg.Output.DefaultHops)
	}

	// Validate max_tokens (should be positive)
	if cfg.Output.MaxTokens <= 0 {
		return fmt.Errorf("%w: max_tokens must be positive, got %d",
			ErrInvalidConfig, cfg.Output.MaxTokens)
	}

	return nil
}

// SaveDefault writes the default configuration to .cx/config.yaml in workDir.
// Creates the .cx directory if it doesn't exist.
func SaveDefault(workDir string) (string, error) {
	configDir, err := EnsureConfigDir(workDir)
	if err != nil {
		return "", err
	}

	configPath := filepath.Join(configDir, ConfigFileName)

	// Check if file already exists
	if _, err := os.Stat(configPath); err == nil {
		return "", fmt.Errorf("config file already exists: %s", configPath)
	}

	cfg := DefaultConfig()
	data, err := yaml.Marshal(cfg)
	if err != nil {
		return "", fmt.Errorf("marshaling config: %w", err)
	}

	// Add header comment
	header := "# cx CLI configuration\n# See https://github.com/anthropics/cx for documentation\n\n"
	data = append([]byte(header), data...)

	if err := os.WriteFile(configPath, data, 0644); err != nil {
		return "", fmt.Errorf("writing config file: %w", err)
	}

	return configPath, nil
}
