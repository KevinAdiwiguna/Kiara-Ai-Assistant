package tools

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func buildMinimalPDF(text string) []byte {
	var buffer bytes.Buffer
	offsets := make([]int, 0, 5)
	writeObject := func(id int, body string) {
		offsets = append(offsets, buffer.Len())
		fmt.Fprintf(&buffer, "%d 0 obj\n%s\nendobj\n", id, body)
	}
	buffer.WriteString("%PDF-1.4\n")
	writeObject(1, "<< /Type /Catalog /Pages 2 0 R >>")
	writeObject(2, "<< /Type /Pages /Kids [3 0 R] /Count 1 >>")
	writeObject(3, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>")
	content := fmt.Sprintf("BT /F1 18 Tf 72 720 Td (%s) Tj ET", text)
	stream := fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(content), content)
	writeObject(4, stream)
	writeObject(5, "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>")
	xrefOffset := buffer.Len()
	buffer.WriteString("xref\n0 6\n0000000000 65535 f \n")
	for _, offset := range offsets {
		fmt.Fprintf(&buffer, "%010d 00000 n \n", offset)
	}
	fmt.Fprintf(&buffer, "trailer\n<< /Size 6 /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", xrefOffset)
	return buffer.Bytes()
}

func buildMinimalDocx(t *testing.T) []byte {
	t.Helper()
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	entry, err := writer.Create("word/document.xml")
	if err != nil {
		t.Fatalf("create docx entry: %v", err)
	}
	xmlBody := `<?xml version="1.0" encoding="UTF-8"?><w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>Halo dari DOCX</w:t></w:r></w:p></w:body></w:document>`
	if _, err := entry.Write([]byte(xmlBody)); err != nil {
		t.Fatalf("write docx entry: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close docx: %v", err)
	}
	return buffer.Bytes()
}

func TestFSManageReadsPDFAndDocx(t *testing.T) {
	ctx := context.Background()
	cwd := managedTempDir(t)
	registry := NewRegistry(nil)

	pdfPath := filepath.Join(cwd, "contoh.pdf")
	if err := os.WriteFile(pdfPath, buildMinimalPDF("Halo dari PDF"), 0o644); err != nil {
		t.Fatalf("write pdf: %v", err)
	}
	output, err := registry.Execute(ctx, "fs_manage", `{"action":"read","path":"contoh.pdf"}`, cwd)
	if err != nil {
		if strings.Contains(err.Error(), "pdftotext tidak ditemukan") {
			t.Skip("pdftotext not installed")
		}
		t.Fatalf("read pdf: %v", err)
	}
	if !strings.Contains(output, "extracted: pdf") || !strings.Contains(output, "Halo dari PDF") {
		t.Errorf("unexpected pdf output: %s", output)
	}

	docxPath := filepath.Join(cwd, "contoh.docx")
	if err := os.WriteFile(docxPath, buildMinimalDocx(t), 0o644); err != nil {
		t.Fatalf("write docx: %v", err)
	}
	output, err = registry.Execute(ctx, "fs_manage", `{"action":"read","path":"contoh.docx"}`, cwd)
	if err != nil {
		t.Fatalf("read docx: %v", err)
	}
	if !strings.Contains(output, "extracted: docx") || !strings.Contains(output, "Halo dari DOCX") {
		t.Errorf("unexpected docx output: %s", output)
	}
}
