package marketledger

import (
	"bytes"
	"context"
	"fmt"
	"html"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Windows uses Edge for the branded PDF. The rendering profile is temporary,
// contains only this document and is not the person's browser profile.
func printWindowsReport(ctx context.Context, title, subtitle string, sections []exportSection) ([]byte, error) {
	edge, err := windowsProgram("msedge.exe", filepath.Join("Microsoft", "Edge", "Application", "msedge.exe"))
	if err != nil {
		return nil, fmt.Errorf("%w: для PDF нужен Microsoft Edge", errConverter)
	}
	dir, err := os.MkdirTemp("", "dvk-markets-pdf-")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	input := filepath.Join(dir, "dvk-report.html")
	if err := os.WriteFile(input, []byte(windowsReportHTML(title, subtitle, sections)), 0600); err != nil {
		return nil, err
	}
	output := filepath.Join(dir, "dvk-report.pdf")
	uri := (&url.URL{Scheme: "file", Path: "/" + filepath.ToSlash(input)}).String()
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, edge, "--headless", "--disable-gpu", "--disable-background-networking", "--no-first-run",
		"--disable-extensions", "--no-pdf-header-footer", "--user-data-dir="+filepath.Join(dir, "profile"), "--print-to-pdf="+output, uri)
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("%w: Microsoft Edge не сохранил PDF", errConverter)
	}
	return readConverted(output, []byte("%PDF-"))
}

func windowsProgram(name, relative string) (string, error) {
	for _, key := range []string{"ProgramFiles(x86)", "ProgramFiles"} {
		root := os.Getenv(key)
		if root != "" {
			path := filepath.Join(root, relative)
			if st, err := os.Stat(path); err == nil && !st.IsDir() {
				return path, nil
			}
		}
	}
	return exec.LookPath(name)
}

func windowsReportHTML(title, subtitle string, sections []exportSection) string {
	var doc strings.Builder
	doc.WriteString(`<!doctype html><html lang="ru"><meta charset="utf-8"><meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline'">
<style>
@page{size:A4 landscape;margin:12mm}*{-webkit-print-color-adjust:exact;print-color-adjust:exact;box-sizing:border-box}
body{margin:0;color:#17171a;font:10px Consolas,"Courier New",monospace}
header{border-top:4px solid transparent;border-image:linear-gradient(90deg,#e8b84a,#e8925a,#e07070,#5e8fd0,#5fb0d8,#8fc79a) 1;padding-top:12px}
h1{font-size:21px;margin:6px 0}h2{font-size:13px;margin:14px 0 5px;break-after:avoid}
.brand,th{color:#2f6fd0;font-weight:bold}.subtitle{color:#55555a}
table{width:100%;border-collapse:collapse;table-layout:fixed;margin-bottom:8px}thead{display:table-header-group}
th,td{text-align:left;padding:5px;border-bottom:1px solid #e2e2e5;overflow-wrap:anywhere}tr{break-inside:avoid}
th,tr:nth-child(even){background:#f6f6f7}h2+table{break-before:avoid}
</style><header><div class="brand">DVK / МАРКЕТЫ</div>`)
	fmt.Fprintf(&doc, "<h1>%s</h1><p class=subtitle>%s</p></header>", html.EscapeString(title), html.EscapeString(subtitle))
	for _, section := range sections {
		fmt.Fprintf(&doc, "<section><h2>%s</h2><table><thead><tr>", html.EscapeString(section.name))
		for _, heading := range section.headers {
			fmt.Fprintf(&doc, "<th>%s</th>", html.EscapeString(heading))
		}
		doc.WriteString("</tr></thead><tbody>")
		for _, row := range section.rows {
			doc.WriteString("<tr>")
			for _, cell := range row {
				fmt.Fprintf(&doc, "<td>%s</td>", html.EscapeString(formatCell(cell)))
			}
			doc.WriteString("</tr>")
		}
		doc.WriteString("</tbody></table></section>")
	}
	doc.WriteString("</html>")
	return doc.String()
}

func convertWindowsDOC(ctx context.Context, sections []exportSection) ([]byte, error) {
	binary, err := exportDOCX("Управленческий отчет", sections)
	if err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp("", "dvk-markets-doc-")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	input, output := filepath.Join(dir, "DVK-Markets.docx"), filepath.Join(dir, "DVK-Markets.doc")
	if err := os.WriteFile(input, binary, 0600); err != nil {
		return nil, err
	}
	wordCtx, stopWord := context.WithTimeout(ctx, 15*time.Second)
	wordErr := launchWordConverter(wordCtx, input, output)
	stopWord()
	if wordErr != nil {
		officeCtx, stopOffice := context.WithTimeout(ctx, 20*time.Second)
		defer stopOffice()
		if err := launchLibreOffice(officeCtx, dir, input); err != nil {
			return nil, fmt.Errorf("%w: для старого DOC нужен Microsoft Word или LibreOffice", errConverter)
		}
	}

	return readConverted(output, []byte("\xd0\xcf\x11\xe0"))
}

func launchWordConverter(ctx context.Context, input, output string) error {
	const script = `
$ErrorActionPreference = 'Stop'
$app = $null
$doc = $null
try {
 $app = New-Object -ComObject Word.Application
 $app.Visible = $false
 $app.DisplayAlerts = 0
 $app.AutomationSecurity = 3
 $doc = $app.Documents.Open($env:DVK_MARKETS_WORD_INPUT, $false, $true)
 $doc.SaveAs2($env:DVK_MARKETS_WORD_OUTPUT, 0)
}
finally {
 if ($null -ne $doc) { $doc.Close(0) }
 if ($null -ne $app) { $app.Quit(0) }
}
`
	cmd := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-Command", script)
	cmd.Env = append(os.Environ(), "DVK_MARKETS_WORD_INPUT="+input, "DVK_MARKETS_WORD_OUTPUT="+output)
	return cmd.Run()
}

func launchLibreOffice(ctx context.Context, dir, input string) error {
	exe, err := windowsProgram("soffice.exe", filepath.Join("LibreOffice", "program", "soffice.exe"))
	if err != nil {
		return err
	}
	uri := (&url.URL{Scheme: "file", Path: "/" + filepath.ToSlash(filepath.Join(dir, "lo-profile"))}).String()
	return exec.CommandContext(ctx, exe, "-env:UserInstallation="+uri, "--headless", "--convert-to", "doc:MS Word 97", "--outdir", dir, input).Run()
}

func readConverted(path string, magic []byte) ([]byte, error) {
	data, err := os.ReadFile(path)
	if err != nil || !bytes.HasPrefix(data, magic) {
		return nil, errConverter
	}
	return data, nil
}
