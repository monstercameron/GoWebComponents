package prerender

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/monstercameron/GoWebComponents/v8/ui"
)

// Target describes the computed output locations for one prerendered route.
type Target struct {
	RoutePath     string
	HTMLFile      string
	BootstrapFile string
	BootstrapURL  string
}

// RouteOutput holds the rendered HTML and optional bootstrap payload for one route.
type RouteOutput struct {
	HTML      string
	Bootstrap []byte
}

// Route configures one prerendered route export.
type Route struct {
	Path            string
	BootstrapFormat string
	Build           func(Target) (RouteOutput, error)
}

// ExportSummary reports the files emitted by Export.
type ExportSummary struct {
	HTMLFiles      []string
	BootstrapFiles []string
}

// Export renders the provided routes and writes HTML files plus optional bootstrap sidecars.
func Export(outputDir string, routes []Route) (ExportSummary, error) {
	outputDir = strings.TrimSpace(outputDir)
	if outputDir == "" {
		return ExportSummary{}, fmt.Errorf("prerender: output directory is required")
	}
	if len(routes) == 0 {
		return ExportSummary{}, fmt.Errorf("prerender: at least one route is required")
	}
	if err := os.MkdirAll(outputDir, 0o755); err != nil {
		return ExportSummary{}, fmt.Errorf("prerender: create output directory %q: %w", outputDir, err)
	}
	// Confine every directory creation and file write to an OS-scoped directory
	// handle so symlink escapes and TOCTOU traversal cannot leave outputDir.
	root, err := os.OpenRoot(outputDir)
	if err != nil {
		return ExportSummary{}, fmt.Errorf("prerender: open output directory %q: %w", outputDir, err)
	}
	defer func() {
		_ = root.Close()
	}()

	summary := ExportSummary{
		HTMLFiles:      make([]string, 0, len(routes)),
		BootstrapFiles: make([]string, 0, len(routes)),
	}
	// Mid-loop errors return the partial summary (not a zeroed one) so callers know which files
	// were already written to disk and can clean them up.
	for _, route := range routes {
		normalizedPath, err := normalizeRoutePath(route.Path)
		if err != nil {
			return summary, err
		}
		if route.Build == nil {
			return summary, fmt.Errorf("prerender: build callback is required for route %q", normalizedPath)
		}

		target := buildTarget(normalizedPath, route.BootstrapFormat)
		result, err := route.Build(target)
		if err != nil {
			return summary, fmt.Errorf("prerender: build %q: %w", normalizedPath, err)
		}
		if strings.TrimSpace(result.HTML) == "" {
			return summary, fmt.Errorf("prerender: route %q returned empty html", normalizedPath)
		}

		if err := writeRootFile(root, target.HTMLFile, []byte(result.HTML)); err != nil {
			return summary, err
		}
		summary.HTMLFiles = append(summary.HTMLFiles, filepath.Join(outputDir, filepath.FromSlash(target.HTMLFile)))

		if target.BootstrapFile == "" || len(result.Bootstrap) == 0 {
			continue
		}
		if err := writeRootFile(root, target.BootstrapFile, result.Bootstrap); err != nil {
			return summary, err
		}
		summary.BootstrapFiles = append(summary.BootstrapFiles, filepath.Join(outputDir, filepath.FromSlash(target.BootstrapFile)))
	}

	return summary, nil
}

// writeRootFile writes data to a relative path inside root, creating parent
// directories within the same root handle.
func writeRootFile(root *os.Root, relative string, data []byte) error {
	relPath := filepath.FromSlash(relative)
	parentDir := filepath.Dir(relPath)
	if parentDir != "." {
		if err := root.MkdirAll(parentDir, 0o755); err != nil {
			return fmt.Errorf("prerender: create directory for %q: %w", relative, err)
		}
	}
	if err := root.WriteFile(relPath, data, 0o644); err != nil {
		return fmt.Errorf("prerender: write %q: %w", relative, err)
	}
	return nil
}

func normalizeRoutePath(parsePath string) (string, error) {
	parsePath = strings.TrimSpace(parsePath)
	if parsePath == "" {
		parsePath = "/"
	}
	if !strings.HasPrefix(parsePath, "/") {
		return "", fmt.Errorf("prerender: route %q must start with '/'", parsePath)
	}
	// Reject backslashes and NUL: filepath.Join treats "\\" as a separator on Windows, so
	// "/a\\..\\..\\x" would pass the "/"-only ".." scan below and still climb out of the output
	// directory; NUL truncates paths in several OS layers.
	if strings.ContainsAny(parsePath, "\\\x00") {
		return "", fmt.Errorf("prerender: route %q must not contain backslashes or NUL", parsePath)
	}
	// Reject ".." segments: the route path is turned into an on-disk file path
	// (buildTarget → filepath.Join → os.WriteFile), so a traversal segment would
	// let a route write outside the export output directory. Defense-in-depth —
	// routes are normally developer-authored, but must not be trusted to be.
	for _, parseSegment := range strings.Split(parsePath, "/") {
		if parseSegment == ".." {
			return "", fmt.Errorf("prerender: route %q must not contain '..' segments", parsePath)
		}
	}
	if parsePath != "/" {
		parsePath = strings.TrimRight(parsePath, "/")
	}
	return parsePath, nil
}

func buildTarget(parseRoutePath string, format string) Target {
	parseTrimmed := strings.Trim(parseRoutePath, "/")
	parseHtmlFile := "index.html"
	if parseTrimmed != "" {
		parseHtmlFile = filepath.ToSlash(filepath.Join(parseTrimmed, "index.html"))
	}

	parseTarget := Target{
		RoutePath: parseRoutePath,
		HTMLFile:  parseHtmlFile,
	}
	if format == "" {
		return parseTarget
	}

	parseExt := bootstrapExtension(format)
	parseBootstrapFile := filepath.ToSlash(filepath.Join("bootstrap", parseTrimmed))
	if parseBootstrapFile == "bootstrap" {
		parseBootstrapFile = filepath.ToSlash(filepath.Join("bootstrap", "index"))
	}
	parseBootstrapFile += parseExt
	parseTarget.BootstrapFile = parseBootstrapFile
	parseTarget.BootstrapURL = "/" + strings.TrimPrefix(parseBootstrapFile, "/")
	return parseTarget
}

func bootstrapExtension(format string) string {
	switch format {
	case ui.SSRBootstrapFormatCBOR:
		return ".cbor"
	case ui.SSRBootstrapFormatJSON:
		return ".json"
	default:
		return ".data"
	}
}
