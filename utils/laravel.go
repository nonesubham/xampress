package utils

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	ProjectTypeWordPress = "wordpress"
	ProjectTypeLaravel   = "laravel"
	ProjectConfigFile    = "xampress.json"
	composerDownloadURL  = "https://getcomposer.org/download/latest-stable/composer.phar"
)

// ProjectConfig is stored in `<project-dir>/xampress.json` to identify and validate XamPress projects.
type ProjectConfig struct {
	Name            string `json:"name"`
	Type            string `json:"type"`
	DbName          string `json:"db_name"`
	CreatedAt       string `json:"created_at"`
	Isolate         bool   `json:"isolate,omitempty"`
	PhpVersion      string `json:"php_version,omitempty"`
	ComposerVersion string `json:"composer_version,omitempty"`
	MySQLVersion    string `json:"mysql_version,omitempty"`
	FrameworkVer    string `json:"framework_version,omitempty"`
	PhpBin          string `json:"php_bin,omitempty"`
	ComposerBin     string `json:"composer_bin,omitempty"`
	MysqlBin        string `json:"mysql_bin,omitempty"`
	MysqldBin       string `json:"mysqld_bin,omitempty"`
	MysqlDataDir    string `json:"mysql_data_dir,omitempty"`
	MysqlPort       int    `json:"mysql_port,omitempty"`
}

// WriteProjectConfig writes `xampress.json` inside the given project directory.
func WriteProjectConfig(sitePath string, pcfg ProjectConfig) error {
	if pcfg.CreatedAt == "" {
		pcfg.CreatedAt = time.Now().Format(time.RFC3339)
	}
	data, err := json.MarshalIndent(pcfg, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(sitePath, ProjectConfigFile), data, 0644)
}

// ReadProjectConfig reads and parses `xampress.json` from the given directory.
func ReadProjectConfig(dirPath string) (*ProjectConfig, error) {
	cfgPath := filepath.Join(dirPath, ProjectConfigFile)
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		return nil, err
	}
	var pcfg ProjectConfig
	if err := json.Unmarshal(data, &pcfg); err != nil {
		return nil, err
	}
	return &pcfg, nil
}

// ValidateLaravelProject verifies that dirPath contains a valid `xampress.json` with `"type": "laravel"` and an `artisan` file.
func ValidateLaravelProject(dirPath string) (*ProjectConfig, error) {
	pcfg, err := ReadProjectConfig(dirPath)
	if err != nil {
		return nil, fmt.Errorf("validation failed: '%s' not found in %s (not a XamPress project)", ProjectConfigFile, dirPath)
	}
	if !strings.EqualFold(pcfg.Type, ProjectTypeLaravel) {
		return nil, fmt.Errorf("validation failed: project '%s' in %s has type '%s', expected 'laravel'", pcfg.Name, dirPath, pcfg.Type)
	}
	artisanPath := filepath.Join(dirPath, "artisan")
	if !fileExists(artisanPath) {
		return nil, fmt.Errorf("validation failed: 'artisan' script not found in %s", dirPath)
	}
	return pcfg, nil
}

// DetectProjectType determines if a site directory is a Laravel or WordPress project.
func DetectProjectType(sitePath string) string {
	if pcfg, err := ReadProjectConfig(sitePath); err == nil && pcfg.Type != "" {
		return strings.ToLower(pcfg.Type)
	}
	if fileExists(filepath.Join(sitePath, "wp-config.php")) {
		return ProjectTypeWordPress
	}
	return ""
}

// EnsureComposerInstalled downloads composer.phar with a progress bar if not already installed.
func EnsureComposerInstalled(cfg *Config) error {
	if cfg.ComposerPath == "" {
		cfg.ComposerPath = filepath.Join(GetXampressHome(), "bin", "composer.phar")
	}
	if fileExists(cfg.ComposerPath) {
		return nil
	}
	ver := cfg.ComposerVersion
	if ver == "" {
		ver = DefaultComposerVersion
	}
	url, err := GetComposerDownloadURLForVersion(ver)
	if err != nil {
		url = composerDownloadURL
	}

	PrintScrn(fmt.Sprintf("\nInstalling Composer (%s)...\n", ver), "cyan", 0, false)
	if err := DownloadWithProgress(url, cfg.ComposerPath, fmt.Sprintf("Downloading Composer %s", ver)); err != nil {
		return fmt.Errorf("failed to download Composer: %w", err)
	}
	_ = os.Chmod(cfg.ComposerPath, 0755)
	return SaveConf(*cfg)
}

// Laravel release support matrix. Laravel 13 (March 2026) is the current major release.
const (
	LatestLaravelMajor = 13
)

// laravelMinPHP maps a Laravel major version to the minimum PHP (major.minor) it requires.
var laravelMinPHP = map[int]string{
	13: "8.3",
	12: "8.2",
	11: "8.2",
	10: "8.1",
}

// NormalizeLaravelVersion turns user input into a Composer constraint for laravel/laravel.
// "" / "latest" -> "^13.0", "13" -> "^13.0", "12.x" -> "^12.0"; anything else (e.g. "11.*", "^12.1", "12.0.3") is passed through.
func NormalizeLaravelVersion(v string) string {
	v = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(v), "v"))
	if v == "" || strings.EqualFold(v, "latest") {
		return fmt.Sprintf("^%d.0", LatestLaravelMajor)
	}
	if m := regexp.MustCompile(`^(\d+)(?:\.x)?$`).FindStringSubmatch(v); m != nil {
		return fmt.Sprintf("^%s.0", m[1])
	}
	return v
}

// LaravelMajorFromConstraint extracts the major version from a Composer constraint ("^12.0", "11.*", "13.1.2").
func LaravelMajorFromConstraint(c string) int {
	m := regexp.MustCompile(`(\d+)`).FindStringSubmatch(c)
	if m == nil {
		return 0
	}
	n, err := strconv.Atoi(m[1])
	if err != nil {
		return 0
	}
	return n
}

// RequiredPHPForLaravel returns the minimum PHP version for the given Laravel constraint, or "" if unknown.
func RequiredPHPForLaravel(constraint string) string {
	return laravelMinPHP[LaravelMajorFromConstraint(constraint)]
}

// phpVersionAtLeast reports whether have (major.minor[.patch]) >= want (major.minor).
func phpVersionAtLeast(have, want string) bool {
	parse := func(s string) (int, int) {
		parts := strings.SplitN(strings.TrimSpace(s), ".", 3)
		maj, _ := strconv.Atoi(parts[0])
		min := 0
		if len(parts) > 1 {
			min, _ = strconv.Atoi(parts[1])
		}
		return maj, min
	}
	hMaj, hMin := parse(have)
	wMaj, wMin := parse(want)
	if hMaj != wMaj {
		return hMaj > wMaj
	}
	return hMin >= wMin
}

// detectPHPVersion returns "major.minor" of the given PHP binary.
func detectPHPVersion(phpBin string) (string, error) {
	out, err := exec.Command(phpBin, "-r", `echo PHP_MAJOR_VERSION.".".PHP_MINOR_VERSION;`).Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// runArtisanStep runs `php artisan <args>` inside sitePath, streaming output.
func runArtisanStep(phpBin, sitePath string, args ...string) error {
	cmd := exec.Command(phpBin, append([]string{filepath.Join(sitePath, "artisan")}, args...)...)
	cmd.Dir = sitePath
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

// CreateLaravelProject creates a new Laravel project via Composer, configures .env, writes xampress.json, and runs initial migrations.
func CreateLaravelProject(projName string) {
	CreateLaravelProjectWithOptions(projName, "", "", "", false, nil)
}

// CreateLaravelProjectWithOptions creates Laravel with custom versions or isolated setup.
//
// Since Laravel 11 the skeleton's Composer `post-create-project-cmd` scripts default to SQLite and run
// migrations immediately (which fails on PHP builds without pdo_sqlite). XamPress therefore installs with
// `--no-scripts` and performs the equivalent steps itself against MySQL:
// .env setup -> package:discover -> key:generate -> migrate.
func CreateLaravelProjectWithOptions(projName string, laravelVer string, phpBin string, compBin string, isolate bool, pcfg *ProjectConfig) {
	dbName, baseFldr := GenProj(projName)
	sitePath := SiteDir(baseFldr)

	// With --isolate the project dir already exists (it holds .xampress/bin), so only treat a real project as a clash.
	if !isolate && ProjExist(baseFldr) {
		PrintScrn("'"+projName+"' project folder already exists, please use another name...\n", "red", 0, false)
		os.Exit(1)
	}
	if ChkDB(dbName) {
		PrintScrn("'"+dbName+"' database already exists...\n", "red", 0, false)
		os.Exit(1)
	}

	cfg := GetConf()
	if phpBin == "" {
		phpBin = cfg.PhpBin
	}
	if compBin == "" {
		if err := EnsureComposerInstalled(&cfg); err != nil {
			Chk_error(err, err.Error())
		}
		compBin = cfg.ComposerPath
	}

	constraint := NormalizeLaravelVersion(laravelVer)

	// Fail fast with a clear message instead of a wall of Composer dependency errors.
	if need := RequiredPHPForLaravel(constraint); need != "" {
		if have, err := detectPHPVersion(phpBin); err == nil && !phpVersionAtLeast(have, need) {
			PrintScrn(fmt.Sprintf("Laravel %s requires PHP >= %s, but the selected PHP is %s.\n", constraint, need, have), "red", 0, false)
			PrintScrn("Hint: use `--isolate --php 8.3`, re-run `xampress setup` with PHP 8.3, or pick an older Laravel via `--version 12`.\n", "yellow", 0, false)
			os.Exit(1)
		}
	}

	PrintScrn(fmt.Sprintf("Creating Laravel project '%s' (laravel/laravel %s) via Composer...\n", baseFldr, constraint), "cyan", 0, false)

	// Composer refuses to create-project into a non-empty dir; for isolated projects install into a temp dir and merge.
	installPath := sitePath
	if isolate {
		installPath = filepath.Join(filepath.Dir(sitePath), "."+baseFldr+"-laravel-tmp")
		_ = os.RemoveAll(installPath)
	}
	cleanup := func() {
		if isolate {
			_ = os.RemoveAll(installPath)
		} else {
			_ = os.RemoveAll(sitePath)
		}
	}

	composerCmd := exec.Command(phpBin, compBin, "create-project", "laravel/laravel:"+constraint, installPath,
		"--prefer-dist", "--no-interaction", "--no-scripts")
	composerCmd.Stdout = os.Stdout
	composerCmd.Stderr = os.Stderr
	if err := composerCmd.Run(); err != nil {
		cleanup()
		Chk_error(err, "Error creating Laravel project via Composer")
	}
	if isolate {
		if err := mergeDir(installPath, sitePath); err != nil {
			cleanup()
			Chk_error(err, "Failed to move Laravel files into isolated project directory: "+err.Error())
		}
		_ = os.RemoveAll(installPath)
	}

	// The skeleton ships an empty SQLite file for its default connection; XamPress uses MySQL instead.
	_ = os.Remove(filepath.Join(sitePath, "database", "database.sqlite"))

	PrintScrn("Creating '"+dbName+"' database for Laravel project...\n", "cyan", 0, false)
	CreateDBase(dbName)

	appURL := fmt.Sprintf("http://%s.local", baseFldr)
	PrintScrn("Configuring Laravel .env for MySQL and generating xampress.json...\n", "cyan", 0, false)
	if err := configureLaravelEnv(sitePath, TitleCase(projName), appURL, dbName, cfg); err != nil {
		Chk_error(err, "Failed to configure Laravel .env: "+err.Error())
	}

	if pcfg == nil {
		pcfg = &ProjectConfig{}
	}
	pcfg.Name = baseFldr
	pcfg.Type = ProjectTypeLaravel
	pcfg.DbName = dbName
	pcfg.FrameworkVer = constraint
	if err := WriteProjectConfig(sitePath, *pcfg); err != nil {
		Chk_error(err, "Failed to write "+ProjectConfigFile+": "+err.Error())
	}

	// Replaces the skipped `post-autoload-dump` / `post-create-project-cmd` Composer scripts.
	PrintScrn("Discovering packages and generating application key...\n", "cyan", 0, false)
	if err := runArtisanStep(phpBin, sitePath, "package:discover", "--ansi"); err != nil {
		PrintScrn("Warning: `php artisan package:discover` failed: "+err.Error()+"\n", "yellow", 0, false)
	}
	if err := runArtisanStep(phpBin, sitePath, "key:generate", "--ansi", "--force"); err != nil {
		PrintScrn("Warning: `php artisan key:generate` failed: "+err.Error()+"\n", "yellow", 0, false)
	}

	// Laravel 11+ stores sessions, cache and queue jobs in the database by default, so migrations are required.
	PrintScrn("Running initial database migrations (`php artisan migrate`)...\n", "cyan", 0, false)
	if err := runArtisanStep(phpBin, sitePath, "migrate", "--force", "--ansi"); err != nil {
		PrintScrn("Warning: initial migrations failed ("+err.Error()+"). Run `xampress artisan --site "+baseFldr+" migrate` once MySQL is reachable.\n", "yellow", 0, false)
	}

	PrintScrn(fmt.Sprintf("\nLaravel project '%s' created successfully!\n", projName), "green", 0, false)
	PrintScrn(fmt.Sprintf("  Project Directory : %s\n", sitePath), "white", 0, false)
	PrintScrn(fmt.Sprintf("  Project Config    : %s\n", filepath.Join(sitePath, ProjectConfigFile)), "white", 0, false)
	PrintScrn(fmt.Sprintf("  Laravel Version   : %s\n", constraint), "white", 0, false)
	PrintScrn(fmt.Sprintf("  Database Name     : %s\n", dbName), "cyan", 0, false)
	if isolate {
		PrintScrn(fmt.Sprintf("  Isolated PHP      : %s\n", pcfg.PhpVersion), "magenta", 0, false)
		PrintScrn(fmt.Sprintf("  Isolated Composer : %s\n", pcfg.ComposerVersion), "magenta", 0, false)
	}
	PrintScrn(fmt.Sprintf("  Start Server      : xampress server start %s\n", baseFldr), "yellow", 0, false)
	PrintScrn(fmt.Sprintf("  Run Artisan (CWD) : cd %s && xampress artisan <command>\n", sitePath), "yellow", 0, false)
	PrintScrn(fmt.Sprintf("  Run Artisan       : xampress artisan --site %s <command>\n\n", baseFldr), "yellow", 0, false)
}

// mergeDir moves every entry of src into dst (dst may already exist).
func mergeDir(src, dst string) error {
	if err := os.MkdirAll(dst, 0755); err != nil {
		return err
	}
	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if err := os.Rename(filepath.Join(src, e.Name()), filepath.Join(dst, e.Name())); err != nil {
			return err
		}
	}
	return nil
}

// LaravelPHPBin returns the PHP binary a Laravel project should use (isolated if configured).
func LaravelPHPBin(pcfg *ProjectConfig) string {
	if pcfg != nil && pcfg.Isolate && pcfg.PhpBin != "" {
		return pcfg.PhpBin
	}
	return GetConf().PhpBin
}

func configureLaravelEnv(sitePath, appName, appURL, dbName string, cfg Config) error {
	envPath := filepath.Join(sitePath, ".env")
	examplePath := filepath.Join(sitePath, ".env.example")

	if !fileExists(envPath) && fileExists(examplePath) {
		data, err := os.ReadFile(examplePath)
		if err != nil {
			return err
		}
		if err := os.WriteFile(envPath, data, 0644); err != nil {
			return err
		}
	}

	data, err := os.ReadFile(envPath)
	if err != nil {
		return err
	}
	content := string(data)

	replacements := map[string]string{
		"APP_NAME":      fmt.Sprintf("\"%s\"", appName),
		"APP_URL":       appURL,
		"DB_CONNECTION": "mysql",
		"DB_HOST":       cfg.Db_host,
		"DB_PORT":       fmt.Sprintf("%d", cfg.Db_port),
		"DB_DATABASE":   dbName,
		"DB_USERNAME":   cfg.Db_user,
		"DB_PASSWORD":   cfg.Db_pass,
	}

	for key, val := range replacements {
		re := regexp.MustCompile(`(?m)^#?\s*` + regexp.QuoteMeta(key) + `=.*$`)
		line := fmt.Sprintf("%s=%s", key, val)
		if re.MatchString(content) {
			content = re.ReplaceAllString(content, line)
		} else {
			content += "\n" + line
		}
	}

	return os.WriteFile(envPath, []byte(content), 0644)
}

// UpdateLaravelAppURL updates APP_URL in the Laravel project's .env file.
func UpdateLaravelAppURL(sitePath, appURL string) {
	envPath := filepath.Join(sitePath, ".env")
	data, err := os.ReadFile(envPath)
	if err != nil {
		return
	}
	re := regexp.MustCompile(`(?m)^APP_URL=.*$`)
	updated := re.ReplaceAllString(string(data), "APP_URL="+appURL)
	_ = os.WriteFile(envPath, []byte(updated), 0644)
}

// RunArtisan validates that targetDir is a XamPress Laravel project via `xampress.json` and executes `php artisan`.
func RunArtisan(targetDir string, artisanArgs []string) {
	pcfg, err := ValidateLaravelProject(targetDir)
	if err != nil {
		PrintScrn("\n"+err.Error()+"\n", "red", 0, false)
		PrintScrn("Hint: Run `xampress artisan` from inside a Laravel project directory containing 'xampress.json', or pass `--site <project-name>`.\n\n", "yellow", 0, false)
		os.Exit(1)
	}

	// Ensure MySQL server is running so database commands like `migrate` or `db:seed` work seamlessly
	if err := EnsureMySQLRunning(); err != nil {
		PrintScrn("Warning: could not auto-start MySQL ("+err.Error()+")\n", "yellow", 0, false)
	}

	phpBin := LaravelPHPBin(pcfg)

	artisanFile := filepath.Join(targetDir, "artisan")
	cmdArgs := append([]string{artisanFile}, artisanArgs...)

	PrintScrn(fmt.Sprintf("[XamPress Laravel: %s] Running: php artisan %s\n", pcfg.Name, strings.Join(artisanArgs, " ")), "cyan", 0, false)

	cmd := exec.Command(phpBin, cmdArgs...)
	cmd.Dir = targetDir
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	if err := cmd.Run(); err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			os.Exit(exitErr.ExitCode())
		}
		Chk_error(err, "Failed to execute artisan command")
	}
}
