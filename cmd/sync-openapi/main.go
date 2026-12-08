// Command sync-openapi deterministically synchronizes canonical shared
// components.schemas from schema/common.openapi.yaml into a target OpenAPI YAML file.
package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/fengyuanluo/bookroom-sdk/schema"
)

func main() {
	if err := run(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintf(os.Stderr, "sync-openapi: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string, stdout, _ *os.File) error {
	fs := flag.NewFlagSet("sync-openapi", flag.ContinueOnError)
	targetPath := fs.String("target", "", "path to target openapi.yaml")
	excludeList := fs.String("exclude", "", "comma-separated schema names to exclude from sync")
	checkOnly := fs.Bool("check", false, "verify target is in sync without modifying it")
	sourcePath := fs.String("source", "", "optional path to common.openapi.yaml (defaults to embedded schema)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if strings.TrimSpace(*targetPath) == "" {
		return errors.New("-target is required")
	}

	commonBytes := schema.CommonOpenAPIYAML
	if strings.TrimSpace(*sourcePath) != "" {
		var err error
		commonBytes, err = os.ReadFile(strings.TrimSpace(*sourcePath))
		if err != nil {
			return fmt.Errorf("read source schema %s: %w", *sourcePath, err)
		}
	}

	targetBytes, err := os.ReadFile(strings.TrimSpace(*targetPath))
	if err != nil {
		return fmt.Errorf("read target %s: %w", *targetPath, err)
	}

	excludes := parseExcludeSet(*excludeList)
	syncedBytes, changedSchemas, err := SyncOpenAPI(targetBytes, commonBytes, excludes)
	if err != nil {
		return err
	}

	if bytes.Equal(targetBytes, syncedBytes) {
		if stdout != nil {
			fmt.Fprintf(stdout, "%s: up to date\n", *targetPath)
		}
		return nil
	}

	if *checkOnly {
		return fmt.Errorf("%s is out of sync with canonical common.openapi.yaml (changed schemas: %s)", *targetPath, strings.Join(changedSchemas, ", "))
	}

	if err := os.WriteFile(strings.TrimSpace(*targetPath), syncedBytes, 0o644); err != nil {
		return fmt.Errorf("write target %s: %w", *targetPath, err)
	}
	if stdout != nil {
		fmt.Fprintf(stdout, "%s: synchronized %d schema(s): %s\n", *targetPath, len(changedSchemas), strings.Join(changedSchemas, ", "))
	}
	return nil
}

func parseExcludeSet(raw string) map[string]bool {
	out := make(map[string]bool)
	for _, part := range strings.Split(raw, ",") {
		if name := strings.TrimSpace(part); name != "" {
			out[name] = true
		}
	}
	return out
}

type schemaBlock struct {
	name        string
	lines       []string
	trailingGap []string
}

type parsedSchemasSection struct {
	lines       []string
	schemasLine int
	sectionEnd  int
	entryIndent int
	preamble    []string
	entries     []schemaBlock
}

// SyncOpenAPI deterministically updates components.schemas in targetYAML using
// shared schemas parsed from commonYAML (skipping any name in excludes).
// It returns the updated YAML bytes and the sorted/ordered list of modified or inserted schema names.
func SyncOpenAPI(targetYAML, commonYAML []byte, excludes map[string]bool) ([]byte, []string, error) {
	crlf := bytes.Contains(targetYAML, []byte("\r\n"))

	commonSec, err := parseSchemasSection(normalizeNewlines(string(commonYAML)))
	if err != nil {
		return nil, nil, fmt.Errorf("parse common schema: %w", err)
	}

	var sharedOrdered []schemaBlock
	sharedByName := make(map[string]schemaBlock)
	for _, entry := range commonSec.entries {
		if excludes[entry.name] {
			continue
		}
		sharedOrdered = append(sharedOrdered, entry)
		sharedByName[entry.name] = entry
	}
	if len(sharedOrdered) == 0 {
		return slices.Clone(targetYAML), nil, nil
	}

	targetNorm := normalizeNewlines(string(targetYAML))
	targetSec, err := parseSchemasSection(targetNorm)
	if err != nil {
		return nil, nil, fmt.Errorf("parse target schema: %w", err)
	}

	reindent := func(lines []string) []string {
		return reindentLines(lines, commonSec.entryIndent, targetSec.entryIndent)
	}

	seenShared := make(map[string]bool)
	var changed []string
	var merged []schemaBlock
	lastSharedIdx := -1

	for _, existing := range targetSec.entries {
		if shared, ok := sharedByName[existing.name]; ok {
			seenShared[existing.name] = true
			newLines := reindent(shared.lines)
			if !slices.Equal(existing.lines, newLines) {
				changed = append(changed, existing.name)
			}
			merged = append(merged, schemaBlock{
				name:        existing.name,
				lines:       newLines,
				trailingGap: slices.Clone(existing.trailingGap),
			})
			lastSharedIdx = len(merged) - 1
		} else {
			merged = append(merged, existing)
		}
	}

	var missing []schemaBlock
	for _, shared := range sharedOrdered {
		if seenShared[shared.name] {
			continue
		}
		changed = append(changed, shared.name)
		missing = append(missing, schemaBlock{
			name:  shared.name,
			lines: reindent(shared.lines),
		})
	}

	if len(missing) > 0 {
		insertAt := len(merged)
		if lastSharedIdx >= 0 {
			insertAt = lastSharedIdx + 1
		}
		updated := make([]schemaBlock, 0, len(merged)+len(missing))
		updated = append(updated, merged[:insertAt]...)
		updated = append(updated, missing...)
		updated = append(updated, merged[insertAt:]...)
		merged = updated
	}

	var outLines []string
	outLines = append(outLines, targetSec.lines[:targetSec.schemasLine+1]...)
	outLines = append(outLines, targetSec.preamble...)
	for _, entry := range merged {
		outLines = append(outLines, entry.lines...)
		outLines = append(outLines, entry.trailingGap...)
	}
	outLines = append(outLines, targetSec.lines[targetSec.sectionEnd:]...)

	outStr := strings.Join(outLines, "\n")
	if strings.HasSuffix(targetNorm, "\n") && !strings.HasSuffix(outStr, "\n") {
		outStr += "\n"
	}
	if !strings.HasSuffix(targetNorm, "\n") {
		outStr = strings.TrimSuffix(outStr, "\n")
	}
	if crlf {
		outStr = strings.ReplaceAll(outStr, "\n", "\r\n")
	}
	return []byte(outStr), changed, nil
}

func normalizeNewlines(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	return s
}

func parseSchemasSection(text string) (*parsedSchemasSection, error) {
	hasTrailingNL := strings.HasSuffix(text, "\n")
	rawLines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	if len(rawLines) == 1 && rawLines[0] == "" && !hasTrailingNL {
		return nil, errors.New("empty YAML document")
	}

	compLine := -1
	compIndent := -1
	for i, line := range rawLines {
		indent, key, ok := parseYAMLKeyLine(line)
		if ok && key == "components" && indent == 0 {
			compLine = i
			compIndent = indent
			break
		}
	}
	if compLine < 0 {
		return nil, errors.New("missing top-level components: key")
	}

	schemasLine := -1
	schemasIndent := -1
	for i := compLine + 1; i < len(rawLines); i++ {
		line := rawLines[i]
		if isBlankOrComment(line) {
			continue
		}
		indent := leadingSpaces(line)
		if indent <= compIndent {
			break
		}
		_, key, ok := parseYAMLKeyLine(line)
		if ok && key == "schemas" {
			schemasLine = i
			schemasIndent = indent
			break
		}
	}
	if schemasLine < 0 {
		return nil, errors.New("missing components.schemas: key")
	}

	sectionEnd := len(rawLines)
	entryIndent := -1
	for i := schemasLine + 1; i < len(rawLines); i++ {
		line := rawLines[i]
		if isBlankOrComment(line) {
			continue
		}
		indent := leadingSpaces(line)
		if indent <= schemasIndent {
			sectionEnd = i
			break
		}
		if entryIndent < 0 || indent < entryIndent {
			if _, _, ok := parseYAMLKeyLine(line); ok {
				entryIndent = indent
			}
		}
	}
	if entryIndent < 0 {
		entryIndent = schemasIndent + 2
	}

	// Trim trailing blank/comment lines at the end of components.schemas back into post-section lines
	// so trailing comments/spacing before another components subsection remain outside schemas.
	for sectionEnd > schemasLine+1 && isBlankOrComment(rawLines[sectionEnd-1]) {
		sectionEnd--
	}

	var entryStarts []int
	var entryNames []string
	for i := schemasLine + 1; i < sectionEnd; i++ {
		indent, key, ok := parseYAMLKeyLine(rawLines[i])
		if ok && indent == entryIndent {
			entryStarts = append(entryStarts, i)
			entryNames = append(entryNames, key)
		}
	}

	var preamble []string
	var entries []schemaBlock
	if len(entryStarts) == 0 {
		preamble = slices.Clone(rawLines[schemasLine+1 : sectionEnd])
	} else {
		preamble = slices.Clone(rawLines[schemasLine+1 : entryStarts[0]])
		for idx, start := range entryStarts {
			end := sectionEnd
			if idx+1 < len(entryStarts) {
				end = entryStarts[idx+1]
			}
			// Preserve blank lines and top-level schema section comments (# ── foo ──)
			// immediately preceding the next schema as trailingGap so they aren't clobbered.
			bodyEnd := end
			for bodyEnd > start+1 {
				prev := rawLines[bodyEnd-1]
				trimmed := strings.TrimSpace(prev)
				if trimmed == "" || (strings.HasPrefix(trimmed, "#") && leadingSpaces(prev) <= entryIndent) {
					bodyEnd--
					continue
				}
				break
			}
			entries = append(entries, schemaBlock{
				name:        entryNames[idx],
				lines:       slices.Clone(rawLines[start:bodyEnd]),
				trailingGap: slices.Clone(rawLines[bodyEnd:end]),
			})
		}
	}

	return &parsedSchemasSection{
		lines:       rawLines,
		schemasLine: schemasLine,
		sectionEnd:  sectionEnd,
		entryIndent: entryIndent,
		preamble:    preamble,
		entries:     entries,
	}, nil
}

func reindentLines(lines []string, fromIndent, toIndent int) []string {
	if fromIndent == toIndent {
		return slices.Clone(lines)
	}
	out := make([]string, len(lines))
	delta := toIndent - fromIndent
	for i, line := range lines {
		if strings.TrimSpace(line) == "" {
			out[i] = ""
			continue
		}
		if delta > 0 {
			out[i] = strings.Repeat(" ", delta) + line
		} else {
			strip := min(-delta, leadingSpaces(line))
			out[i] = line[strip:]
		}
	}
	return out
}

func leadingSpaces(line string) int {
	n := 0
	for n < len(line) && line[n] == ' ' {
		n++
	}
	return n
}

func isBlankOrComment(line string) bool {
	trimmed := strings.TrimSpace(line)
	return trimmed == "" || strings.HasPrefix(trimmed, "#")
}

func parseYAMLKeyLine(line string) (indent int, key string, ok bool) {
	if isBlankOrComment(line) {
		return 0, "", false
	}
	indent = leadingSpaces(line)
	rest := line[indent:]
	if strings.HasPrefix(rest, "-") {
		return 0, "", false
	}
	colon := strings.IndexByte(rest, ':')
	if colon <= 0 {
		return 0, "", false
	}
	after := rest[colon+1:]
	if after != "" && after[0] != ' ' && after[0] != '\t' {
		return 0, "", false
	}
	key = strings.TrimSpace(rest[:colon])
	key = strings.Trim(key, `"'`)
	if key == "" || strings.ContainsAny(key, " \t{}") {
		return 0, "", false
	}
	return indent, key, true
}
