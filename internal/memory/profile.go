package memory

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
)

const (
	MemoryFileEnv          = "KIARA_MEMORY_FILE"
	OwnerProfileHeading    = "## Owner Profile (Kevin)"
	PeopleContactsHeading  = "## People & Contacts"
	defaultMemoryFileTitle = "# MEMORY.md — Profil Owner & Buku Kenalan Kiara"
)

type ContactProfile struct {
	UserID   string
	Name     string
	Nickname string
	Note     string
}

type ProfileStore struct {
	path string
	mu   sync.Mutex
}

type markdownSection struct {
	heading string
	body    []string
}

type markdownDocument struct {
	preamble []string
	sections []markdownSection
}

func MemoryFilePath() string {
	if configured := strings.TrimSpace(os.Getenv(MemoryFileEnv)); configured != "" {
		if expanded, err := expandHomePath(configured); err == nil {
			return expanded
		}
		return configured
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ".kiara-memory.md"
	}
	return filepath.Join(home, ".config", "kiara-agent", "MEMORY.md")
}

func expandHomePath(value string) (string, error) {
	if value == "~" {
		return os.UserHomeDir()
	}
	if !strings.HasPrefix(value, "~/") {
		return value, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, value[2:]), nil
}

func NewProfileStore(path string) *ProfileStore {
	if strings.TrimSpace(path) == "" {
		path = MemoryFilePath()
	}
	return &ProfileStore{path: path}
}

func (s *ProfileStore) Path() string {
	return s.path
}

func (s *ProfileStore) OwnerProfile() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	doc, _, err := s.load()
	if err != nil {
		return "", err
	}
	section, ok := findSection(doc, OwnerProfileHeading)
	if !ok {
		return "", nil
	}
	return strings.TrimSpace(strings.Join(section.body, "\n")), nil
}

func (s *ProfileStore) Contact(userID string) (ContactProfile, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	target := strings.TrimSpace(userID)
	if target == "" {
		return ContactProfile{}, false, nil
	}
	doc, _, err := s.load()
	if err != nil {
		return ContactProfile{}, false, err
	}
	section, ok := findSection(doc, PeopleContactsHeading)
	if !ok {
		return ContactProfile{}, false, nil
	}
	for _, line := range section.body {
		contact, matched := parseContactLine(line)
		if matched && contact.UserID == target {
			return contact, true, nil
		}
	}
	return ContactProfile{}, false, nil
}

func (s *ProfileStore) UpsertOwnerFact(note string) error {
	cleaned := sanitizeSingleLine(note)
	if cleaned == "" {
		return errors.New("note wajib diisi untuk owner_fact")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	doc, _, err := s.load()
	if err != nil {
		return err
	}
	section := ensureSection(&doc, OwnerProfileHeading)
	for _, line := range section.body {
		if strings.EqualFold(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "-")), cleaned) {
			return nil
		}
	}
	section.body = appendTrimmedLine(section.body, "- "+cleaned)
	return s.save(doc)
}

func (s *ProfileStore) UpsertContact(userID, targetName, note string) (ContactProfile, error) {
	target := sanitizeSingleLine(userID)
	if target == "" {
		return ContactProfile{}, errors.New("target_user_id wajib diisi untuk contact_profile")
	}
	name, nickname := parseTargetName(targetName)
	if name == "" {
		return ContactProfile{}, errors.New("target_name wajib diisi untuk contact_profile")
	}
	cleanedNote := sanitizeSingleLine(note)
	if cleanedNote == "" {
		return ContactProfile{}, errors.New("note wajib diisi untuk contact_profile")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	doc, _, err := s.load()
	if err != nil {
		return ContactProfile{}, err
	}
	section := ensureSection(&doc, PeopleContactsHeading)
	var merged ContactProfile
	found := false
	kept := make([]string, 0, len(section.body))
	for _, line := range section.body {
		contact, matched := parseContactLine(line)
		if !matched || contact.UserID != target {
			kept = append(kept, line)
			continue
		}
		if !found {
			merged = contact
			found = true
		} else {
			if merged.Name == "" {
				merged.Name = contact.Name
			}
			if merged.Nickname == "" {
				merged.Nickname = contact.Nickname
			}
			merged.Note = mergeNotes(merged.Note, contact.Note)
		}
	}
	if !found {
		merged = ContactProfile{UserID: target, Name: name, Nickname: nickname, Note: cleanedNote}
	} else {
		if name != "" {
			merged.Name = name
		}
		if nickname != "" {
			merged.Nickname = nickname
		}
		merged.Note = mergeNotes(merged.Note, cleanedNote)
	}
	kept = appendTrimmedLine(kept, renderContactLine(merged))
	section.body = kept
	if err := s.save(doc); err != nil {
		return ContactProfile{}, err
	}
	return merged, nil
}

var contactLinePattern = regexp.MustCompile(`^-\s+\[UserID:\s*([^\]]+)\]\s*\*\*(.+?)\*\*(?:\s*\(panggilan:\s*([^)]+)\))?\s*:\s*(.*)$`)

var targetNamePattern = regexp.MustCompile(`^(.+?)\s*\(panggilan:\s*([^)]+)\)\s*$`)

func parseContactLine(line string) (ContactProfile, bool) {
	matches := contactLinePattern.FindStringSubmatch(strings.TrimSpace(line))
	if matches == nil {
		return ContactProfile{}, false
	}
	return ContactProfile{
		UserID:   strings.TrimSpace(matches[1]),
		Name:     strings.TrimSpace(matches[2]),
		Nickname: strings.TrimSpace(matches[3]),
		Note:     strings.TrimSpace(matches[4]),
	}, true
}

func parseTargetName(raw string) (string, string) {
	cleaned := sanitizeSingleLine(raw)
	if cleaned == "" {
		return "", ""
	}
	if matches := targetNamePattern.FindStringSubmatch(cleaned); matches != nil {
		return strings.TrimSpace(matches[1]), strings.TrimSpace(matches[2])
	}
	return cleaned, ""
}

func renderContactLine(contact ContactProfile) string {
	name := sanitizeSingleLine(contact.Name)
	nickname := sanitizeSingleLine(contact.Nickname)
	note := sanitizeSingleLine(contact.Note)
	if note != "" && !hasTerminalPunctuation(note) {
		note += "."
	}
	nicknamePart := ""
	if nickname != "" {
		nicknamePart = fmt.Sprintf(" (panggilan: %s)", nickname)
	}
	return fmt.Sprintf("- [UserID: %s] **%s**%s: %s", contact.UserID, name, nicknamePart, note)
}

func hasTerminalPunctuation(value string) bool {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return false
	}
	last := trimmed[len(trimmed)-1]
	return last == '.' || last == '!' || last == '?' || strings.HasSuffix(trimmed, "…")
}

func mergeNotes(existing, addition string) string {
	left := strings.TrimSpace(existing)
	right := strings.TrimSpace(addition)
	if left == "" {
		return right
	}
	if right == "" {
		return left
	}
	leftClean := strings.TrimRight(left, ".!? ")
	rightClean := strings.TrimRight(right, ".!? ")
	if strings.EqualFold(leftClean, rightClean) {
		return left
	}
	leftLower := strings.ToLower(left)
	rightLower := strings.ToLower(right)
	if strings.Contains(leftLower, rightLower) {
		return left
	}
	if strings.Contains(rightLower, leftLower) {
		return right
	}
	parts := splitNoteParts(left)
	seen := make(map[string]bool, len(parts))
	for _, part := range parts {
		seen[strings.ToLower(part)] = true
	}
	for _, part := range splitNoteParts(right) {
		key := strings.ToLower(part)
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		parts = append(parts, part)
	}
	merged := strings.Join(parts, "; ")
	if !hasTerminalPunctuation(merged) {
		merged += "."
	}
	return merged
}

func splitNoteParts(value string) []string {
	rawParts := strings.FieldsFunc(value, func(char rune) bool {
		return char == ';'
	})
	if len(rawParts) == 1 {
		rawParts = strings.Split(value, ". ")
	}
	parts := make([]string, 0, len(rawParts))
	for _, raw := range rawParts {
		part := strings.TrimSpace(strings.TrimRight(raw, ".!? "))
		if part != "" {
			parts = append(parts, part)
		}
	}
	return parts
}

func sanitizeSingleLine(value string) string {
	fields := strings.Fields(value)
	return strings.Join(fields, " ")
}

func (s *ProfileStore) load() (markdownDocument, bool, error) {
	raw, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return defaultDocument(), false, nil
	}
	if err != nil {
		return markdownDocument{}, false, fmt.Errorf("read MEMORY.md: %w", err)
	}
	return parseDocument(string(raw)), true, nil
}

func defaultDocument() markdownDocument {
	doc := markdownDocument{
		preamble: []string{defaultMemoryFileTitle, ""},
	}
	ensureSection(&doc, OwnerProfileHeading)
	ensureSection(&doc, PeopleContactsHeading)
	return doc
}

func parseDocument(raw string) markdownDocument {
	lines := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")
	doc := markdownDocument{}
	current := -1
	for _, line := range lines {
		if strings.HasPrefix(line, "## ") {
			doc.sections = append(doc.sections, markdownSection{heading: strings.TrimSpace(line)})
			current = len(doc.sections) - 1
			continue
		}
		if current < 0 {
			doc.preamble = append(doc.preamble, line)
			continue
		}
		doc.sections[current].body = append(doc.sections[current].body, line)
	}
	if len(doc.preamble) == 0 {
		doc.preamble = []string{defaultMemoryFileTitle, ""}
	}
	return doc
}

func findSection(doc markdownDocument, heading string) (*markdownSection, bool) {
	for index := range doc.sections {
		if doc.sections[index].heading == heading {
			return &doc.sections[index], true
		}
	}
	return nil, false
}

func ensureSection(doc *markdownDocument, heading string) *markdownSection {
	if section, ok := findSection(*doc, heading); ok {
		return section
	}
	doc.sections = append(doc.sections, markdownSection{heading: heading})
	return &doc.sections[len(doc.sections)-1]
}

func appendTrimmedLine(body []string, line string) []string {
	trimmed := trimBlankLines(body)
	return append(trimmed, line)
}

func trimBlankLines(lines []string) []string {
	start := 0
	end := len(lines)
	for start < end && strings.TrimSpace(lines[start]) == "" {
		start++
	}
	for end > start && strings.TrimSpace(lines[end-1]) == "" {
		end--
	}
	result := make([]string, end-start)
	copy(result, lines[start:end])
	return result
}

func (s *ProfileStore) save(doc markdownDocument) error {
	var builder strings.Builder
	preamble := trimBlankLines(doc.preamble)
	for _, line := range preamble {
		builder.WriteString(line)
		builder.WriteString("\n")
	}
	for _, section := range doc.sections {
		if builder.Len() > 0 && !strings.HasSuffix(builder.String(), "\n\n") {
			builder.WriteString("\n")
		}
		builder.WriteString(section.heading)
		builder.WriteString("\n")
		body := trimBlankLines(section.body)
		if len(body) > 0 {
			builder.WriteString("\n")
			for _, line := range body {
				builder.WriteString(line)
				builder.WriteString("\n")
			}
		}
	}
	content := strings.TrimRight(builder.String(), "\n") + "\n"
	directory := filepath.Dir(s.path)
	if err := os.MkdirAll(directory, 0700); err != nil {
		return fmt.Errorf("create MEMORY.md directory: %w", err)
	}
	temp, err := os.CreateTemp(directory, ".MEMORY-*.tmp")
	if err != nil {
		return fmt.Errorf("create MEMORY.md temp file: %w", err)
	}
	tempPath := temp.Name()
	cleanup := func() {
		_ = temp.Close()
		_ = os.Remove(tempPath)
	}
	if err := temp.Chmod(0600); err != nil {
		cleanup()
		return fmt.Errorf("chmod MEMORY.md temp file: %w", err)
	}
	if _, err := temp.WriteString(content); err != nil {
		cleanup()
		return fmt.Errorf("write MEMORY.md: %w", err)
	}
	if err := temp.Close(); err != nil {
		_ = os.Remove(tempPath)
		return fmt.Errorf("close MEMORY.md: %w", err)
	}
	if err := os.Rename(tempPath, s.path); err != nil {
		_ = os.Remove(tempPath)
		return fmt.Errorf("replace MEMORY.md: %w", err)
	}
	return nil
}
