package marketledger

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"fmt"
	"strings"
)

const wordNS = "http://schemas.openxmlformats.org/wordprocessingml/2006/main"
const relNS = "http://schemas.openxmlformats.org/package/2006/relationships"
const officeRelNS = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/"
const docxContentTypes = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">
 <Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>
 <Default Extension="xml" ContentType="application/xml"/>
 <Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/>
 <Override PartName="/word/styles.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.styles+xml"/>
</Types>`
const docxStyles = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<w:styles xmlns:w="` + wordNS + `">
 <w:docDefaults><w:rPrDefault><w:rPr><w:rFonts w:ascii="Courier New" w:hAnsi="Courier New" w:cs="Courier New"/><w:sz w:val="20"/></w:rPr></w:rPrDefault></w:docDefaults>
 <w:style w:type="paragraph" w:default="1" w:styleId="Normal"><w:name w:val="Normal"/><w:pPr><w:spacing w:after="75"/></w:pPr></w:style>
 <w:style w:type="paragraph" w:styleId="Brand"><w:name w:val="DVK"/><w:basedOn w:val="Normal"/><w:pPr><w:keepNext/><w:pBdr><w:bottom w:val="single" w:sz="10" w:space="6" w:color="5E8FD0"/></w:pBdr><w:spacing w:after="180"/></w:pPr><w:rPr><w:b/><w:color w:val="2F6FD0"/><w:sz w:val="20"/></w:rPr></w:style>
 <w:style w:type="paragraph" w:styleId="Heading1"><w:name w:val="heading 1"/><w:basedOn w:val="Normal"/><w:pPr><w:keepNext/><w:spacing w:after="130"/><w:outlineLvl w:val="0"/></w:pPr><w:rPr><w:b/><w:color w:val="17171A"/><w:sz w:val="32"/></w:rPr></w:style>
 <w:style w:type="paragraph" w:styleId="Heading2"><w:name w:val="heading 2"/><w:basedOn w:val="Normal"/><w:pPr><w:keepNext/><w:spacing w:before="180" w:after="80"/><w:outlineLvl w:val="1"/></w:pPr><w:rPr><w:b/><w:color w:val="17171A"/><w:sz w:val="24"/></w:rPr></w:style>
</w:styles>`

func exportDOCX(title string, sections []exportSection) ([]byte, error) {
	var buf bytes.Buffer
	doc := zip.NewWriter(&buf)
	relHeader := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><Relationships xmlns="` + relNS + `">`
	mainDoc := docxDocument(title, sections)
	for _, file := range []struct{ name, data string }{
		{"[Content_Types].xml", docxContentTypes},
		{"_rels/.rels", relHeader + `<Relationship Id="rId1" Type="` + officeRelNS + `officeDocument" Target="word/document.xml"/></Relationships>`},
		{"word/document.xml", mainDoc},
		{"word/styles.xml", docxStyles},
		{"word/_rels/document.xml.rels", relHeader + `<Relationship Id="rId1" Type="` + officeRelNS + `styles" Target="styles.xml"/></Relationships>`},
	} {
		part, err := doc.Create(file.name)
		if err != nil {
			return nil, err
		}
		if _, err := part.Write([]byte(file.data)); err != nil {
			return nil, err
		}
	}
	if err := doc.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func docxDocument(title string, sections []exportSection) string {
	var out strings.Builder
	out.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?><w:document xmlns:w="` + wordNS + `"><w:body>`)
	wordHeading(&out, "Brand", "DVK / МАРКЕТЫ")
	wordHeading(&out, "Heading1", title)
	for _, s := range sections {
		wordHeading(&out, "Heading2", s.name)
		if len(s.rows) == 0 {
			out.WriteString("<w:p>")
			wordText(&out, "Нет операций", false)
			out.WriteString("</w:p>")
			continue
		}
		const tableWidth = 9380
		widths := make([]int, len(s.headers))
		for i := range widths {
			widths[i] = tableWidth / len(widths)
		}
		if len(widths) == 2 {
			widths[0], widths[1] = 3900, tableWidth-3900
		}
		out.WriteString(`<w:tbl><w:tblPr><w:tblW w:w="9380" w:type="dxa"/><w:tblBorders><w:top w:val="single" w:sz="4" w:color="54545A"/><w:left w:val="single" w:sz="4" w:color="54545A"/><w:bottom w:val="single" w:sz="4" w:color="54545A"/><w:right w:val="single" w:sz="4" w:color="54545A"/><w:insideH w:val="single" w:sz="4" w:color="E2E2E5"/><w:insideV w:val="single" w:sz="4" w:color="E2E2E5"/></w:tblBorders><w:tblLayout w:type="fixed"/></w:tblPr><w:tblGrid>`)
		for _, width := range widths {
			fmt.Fprintf(&out, `<w:gridCol w:w="%d"/>`, width)
		}
		out.WriteString("</w:tblGrid>")
		headers := make([]any, len(s.headers))
		for i, h := range s.headers {
			headers[i] = h
		}
		wordRow(&out, widths, headers, true)
		for _, row := range s.rows {
			wordRow(&out, widths, row, false)
		}
		out.WriteString("</w:tbl>")
	}
	out.WriteString(`<w:sectPr><w:pgSz w:w="11906" w:h="16838"/><w:pgMar w:top="900" w:right="1150" w:bottom="900" w:left="1150" w:header="440" w:footer="440" w:gutter="0"/></w:sectPr></w:body></w:document>`)
	return out.String()
}

func wordHeading(out *strings.Builder, style, title string) {
	fmt.Fprintf(out, `<w:p><w:pPr><w:pStyle w:val="%s"/></w:pPr>`, style)
	wordText(out, title, false)
	out.WriteString("</w:p>")
}

func wordRow(out *strings.Builder, widths []int, row []any, header bool) {
	out.WriteString("<w:tr><w:trPr><w:cantSplit/>")
	if header {
		out.WriteString("<w:tblHeader/>")
	}
	out.WriteString("</w:trPr>")
	for i, value := range row {
		fmt.Fprintf(out, `<w:tc><w:tcPr><w:tcW w:w="%d" w:type="dxa"/>`, widths[i])
		if header {
			out.WriteString(`<w:shd w:val="clear" w:color="auto" w:fill="F6F6F7"/>`)
		}
		out.WriteString(`</w:tcPr><w:p><w:pPr><w:spacing w:after="55" w:before="55"/>`)
		switch value.(type) {
		case int64, float64:
			out.WriteString(`<w:jc w:val="right"/>`)
		}
		out.WriteString("</w:pPr>")
		wordText(out, formatCell(value), header)
		out.WriteString("</w:p></w:tc>")
	}
	out.WriteString("</w:tr>")
}

func wordText(out *strings.Builder, text string, bold bool) {
	out.WriteString("<w:r>")
	if bold {
		out.WriteString("<w:rPr><w:b/></w:rPr>")
	}
	out.WriteString(`<w:t xml:space="preserve">`)
	_ = xml.EscapeText(out, []byte(text))
	out.WriteString("</w:t></w:r>")
}
