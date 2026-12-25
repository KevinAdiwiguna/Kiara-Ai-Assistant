package tools

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

const documentCommandTimeout = 20 * time.Second

func extractDocumentText(ctx context.Context, path string) (string, string, bool, error) {
	lower := strings.ToLower(path)
	switch {
	case strings.HasSuffix(lower, ".pdf"):
		text, err := extractPDFText(ctx, path)
		return text, "pdf", true, err
	case strings.HasSuffix(lower, ".docx"):
		text, err := extractZippedText(path, "word/document.xml", []string{"t"}, []string{"p"})
		return text, "docx", true, err
	case strings.HasSuffix(lower, ".xlsx"):
		text, err := extractXLSXText(path)
		return text, "xlsx", true, err
	case strings.HasSuffix(lower, ".pptx"):
		text, err := extractPresentationText(path)
		return text, "pptx", true, err
	case strings.HasSuffix(lower, ".odt"):
		text, err := extractZippedText(path, "content.xml", []string{"p"}, nil)
		return text, "odt", true, err
	}

	file, err := os.Open(path)
	if err != nil {
		return "", "", false, nil
	}
	defer file.Close()
	header := make([]byte, 5)
	count, _ := io.ReadFull(file, header)
	if bytes.HasPrefix(header[:count], []byte("%PDF-")) {
		text, err := extractPDFText(ctx, path)
		return text, "pdf", true, err
	}
	return "", "", false, nil
}

func extractPDFText(ctx context.Context, path string) (string, error) {
	binary, err := exec.LookPath("pdftotext")
	if err != nil {
		return "", errors.New("pdftotext tidak ditemukan; instal paket poppler untuk membaca PDF")
	}
	runCtx, cancel := context.WithTimeout(ctx, documentCommandTimeout)
	defer cancel()
	stdout := newLimitedBuffer(maxFileReadBytes)
	stderr := newLimitedBuffer(maxCommandOutputBytes)
	command := exec.CommandContext(runCtx, binary, "-layout", path, "-")
	command.Stdout = stdout
	command.Stderr = stderr
	if err := command.Run(); err != nil {
		if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
			return "", fmt.Errorf("pdftotext melewati batas waktu %s", documentCommandTimeout)
		}
		message := strings.TrimSpace(stderr.String())
		if message == "" {
			message = err.Error()
		}
		return "", fmt.Errorf("pdftotext gagal: %s", message)
	}
	text := strings.TrimSpace(stdout.String())
	if stdout.Truncated() {
		text += "\n… (isi PDF dipotong)"
	}
	if text == "" {
		return "(PDF tidak berisi teks yang bisa diekstrak; mungkin hasil scan gambar)", nil
	}
	return text, nil
}

func extractZippedText(path, entryName string, textTags, paragraphTags []string) (string, error) {
	reader, err := zip.OpenReader(path)
	if err != nil {
		return "", fmt.Errorf("buka arsip dokumen: %w", err)
	}
	defer reader.Close()
	for _, entry := range reader.File {
		if entry.Name != entryName {
			continue
		}
		file, err := entry.Open()
		if err != nil {
			return "", fmt.Errorf("buka %s: %w", entryName, err)
		}
		defer file.Close()
		text, err := collectTextTags(file, textTags, paragraphTags)
		if err != nil {
			return "", err
		}
		text = strings.TrimSpace(text)
		if text == "" {
			return "(dokumen tidak berisi teks)", nil
		}
		return text, nil
	}
	return "", fmt.Errorf("entri %s tidak ditemukan di arsip", entryName)
}

func collectTextTags(reader io.Reader, textTags, paragraphTags []string) (string, error) {
	textSet := make(map[string]bool, len(textTags))
	for _, tag := range textTags {
		textSet[tag] = true
	}
	paragraphSet := make(map[string]bool, len(paragraphTags))
	for _, tag := range paragraphTags {
		paragraphSet[tag] = true
	}
	decoder := xml.NewDecoder(io.LimitReader(reader, 4<<20))
	var builder strings.Builder
	depth := 0
	for {
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", fmt.Errorf("parse XML dokumen: %w", err)
		}
		switch value := token.(type) {
		case xml.StartElement:
			if textSet[value.Name.Local] {
				depth++
			}
		case xml.EndElement:
			if textSet[value.Name.Local] {
				depth--
			}
			if paragraphSet[value.Name.Local] {
				builder.WriteString("\n")
			}
		case xml.CharData:
			if depth > 0 {
				builder.Write(value)
			}
		}
	}
	return normalizeExtractedText(builder.String()), nil
}

func extractXLSXText(path string) (string, error) {
	reader, err := zip.OpenReader(path)
	if err != nil {
		return "", fmt.Errorf("buka arsip xlsx: %w", err)
	}
	defer reader.Close()
	entries := make(map[string]*zip.File, len(reader.File))
	var sheets []string
	for _, entry := range reader.File {
		entries[entry.Name] = entry
		if strings.HasPrefix(entry.Name, "xl/worksheets/sheet") && strings.HasSuffix(entry.Name, ".xml") {
			sheets = append(sheets, entry.Name)
		}
	}
	sort.Strings(sheets)
	shared := make([]string, 0)
	if entry, ok := entries["xl/sharedStrings.xml"]; ok {
		file, openErr := entry.Open()
		if openErr == nil {
			shared, _ = parseSharedStrings(file)
			file.Close()
		}
	}
	var builder strings.Builder
	for _, name := range sheets {
		entry := entries[name]
		file, openErr := entry.Open()
		if openErr != nil {
			return "", fmt.Errorf("buka %s: %w", name, openErr)
		}
		text, parseErr := parseXLSXSheet(file, shared)
		file.Close()
		if parseErr != nil {
			return "", parseErr
		}
		if strings.TrimSpace(text) == "" {
			continue
		}
		fmt.Fprintf(&builder, "## %s\n%s\n", filepath.Base(name), strings.TrimSpace(text))
	}
	result := strings.TrimSpace(builder.String())
	if result == "" {
		return "(spreadsheet tidak berisi teks)", nil
	}
	return result, nil
}

func parseSharedStrings(reader io.Reader) ([]string, error) {
	decoder := xml.NewDecoder(io.LimitReader(reader, 4<<20))
	var values []string
	var current strings.Builder
	inItem := false
	inText := false
	for {
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		switch value := token.(type) {
		case xml.StartElement:
			if value.Name.Local == "si" {
				inItem = true
				current.Reset()
			}
			if value.Name.Local == "t" {
				inText = true
			}
		case xml.EndElement:
			if value.Name.Local == "si" && inItem {
				values = append(values, current.String())
				inItem = false
			}
			if value.Name.Local == "t" {
				inText = false
			}
		case xml.CharData:
			if inItem && inText {
				current.Write(value)
			}
		}
	}
	return values, nil
}

func parseXLSXSheet(reader io.Reader, shared []string) (string, error) {
	decoder := xml.NewDecoder(io.LimitReader(reader, 8<<20))
	var builder strings.Builder
	cellType := ""
	valueText := ""
	inlineText := ""
	inValue := false
	inInlineText := false
	for {
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", err
		}
		switch value := token.(type) {
		case xml.StartElement:
			switch value.Name.Local {
			case "c":
				cellType = ""
				for _, attribute := range value.Attr {
					if attribute.Name.Local == "t" {
						cellType = attribute.Value
					}
				}
				valueText = ""
				inlineText = ""
			case "v":
				inValue = true
			case "t":
				inInlineText = true
			}
		case xml.EndElement:
			switch value.Name.Local {
			case "v":
				inValue = false
			case "t":
				inInlineText = false
			case "c":
				text := valueText
				if cellType == "s" {
					if index, convErr := strconv.Atoi(strings.TrimSpace(valueText)); convErr == nil && index >= 0 && index < len(shared) {
						text = shared[index]
					}
				} else if cellType == "inlineStr" {
					text = inlineText
				}
				if text != "" {
					builder.WriteString(text)
				}
				builder.WriteString("\t")
			case "row":
				builder.WriteString("\n")
			}
		case xml.CharData:
			if inValue {
				valueText += string(value)
			}
			if inInlineText {
				inlineText += string(value)
			}
		}
	}
	return normalizeExtractedText(builder.String()), nil
}

func extractPresentationText(path string) (string, error) {
	reader, err := zip.OpenReader(path)
	if err != nil {
		return "", fmt.Errorf("buka arsip pptx: %w", err)
	}
	defer reader.Close()
	var slides []*zip.File
	for _, entry := range reader.File {
		if strings.HasPrefix(entry.Name, "ppt/slides/slide") && strings.HasSuffix(entry.Name, ".xml") {
			slides = append(slides, entry)
		}
	}
	sort.Slice(slides, func(left, right int) bool {
		return slides[left].Name < slides[right].Name
	})
	var builder strings.Builder
	for _, entry := range slides {
		file, openErr := entry.Open()
		if openErr != nil {
			return "", fmt.Errorf("buka %s: %w", entry.Name, openErr)
		}
		text, parseErr := collectTextTags(file, []string{"t"}, []string{"p"})
		file.Close()
		if parseErr != nil {
			return "", parseErr
		}
		if strings.TrimSpace(text) == "" {
			continue
		}
		fmt.Fprintf(&builder, "## %s\n%s\n", filepath.Base(entry.Name), strings.TrimSpace(text))
	}
	result := strings.TrimSpace(builder.String())
	if result == "" {
		return "(presentasi tidak berisi teks)", nil
	}
	return result, nil
}

func normalizeExtractedText(value string) string {
	lines := strings.Split(strings.ReplaceAll(value, "\r\n", "\n"), "\n")
	kept := make([]string, 0, len(lines))
	blank := false
	for _, line := range lines {
		line = strings.TrimRight(line, " \t\r")
		if strings.TrimSpace(line) == "" {
			if blank || len(kept) == 0 {
				continue
			}
			blank = true
			kept = append(kept, "")
			continue
		}
		blank = false
		kept = append(kept, line)
	}
	return strings.TrimSpace(strings.Join(kept, "\n"))
}
