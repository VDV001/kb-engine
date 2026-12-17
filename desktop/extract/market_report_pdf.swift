import Foundation
import CoreGraphics
import CoreText

struct MarketPDFInput: Decodable {
    let title: String
    let subtitle: String
    let sections: [MarketPDFSection]
}

struct MarketPDFSection: Decodable {
    let name: String
    let headers: [String]
    let rows: [[String]]
}

// The print palette follows the light theme of DVK. Menlo is the installed
// macOS fallback for the JetBrains Mono used by the window.
private func marketColor(_ rgb: UInt32) -> CGColor {
    return CGColor(
        red: CGFloat((rgb >> 16) & 255) / 255,
        green: CGFloat((rgb >> 8) & 255) / 255,
        blue: CGFloat(rgb & 255) / 255,
        alpha: 1
    )
}

private final class MarketPDFLayout {
    let input: MarketPDFInput
    let context: CGContext
    let size: CGSize
    let inset: CGFloat = 34
    let ink = marketColor(0x17171a)
    let muted = marketColor(0x55555a)
    let paper = marketColor(0xf6f6f7)
    let rule = marketColor(0xe2e2e5)
    let accent = marketColor(0x2f6fd0)
    let regular = CTFontCreateWithName("Menlo-Regular" as CFString, 9, nil)
    let small = CTFontCreateWithName("Menlo-Regular" as CFString, 8, nil)
    let label = CTFontCreateWithName("Menlo-Bold" as CFString, 10, nil)
    let title = CTFontCreateWithName("Menlo-Bold" as CFString, 20, nil)
    var y: CGFloat = 0
    var page = 0

    init(input: MarketPDFInput, context: CGContext, size: CGSize) {
        self.input = input
        self.context = context
        self.size = size
    }

    var contentWidth: CGFloat { size.width - 2 * inset }

    func rect(_ color: CGColor, x: CGFloat, y: CGFloat, width: CGFloat, height: CGFloat) {
        context.setFillColor(color)
        context.fill(CGRect(x: x, y: y, width: width, height: height))
    }

    func lines(_ text: String, font: CTFont, color: CGColor, width: CGFloat) -> [CTLine] {
        let NS = text as NSString
        let string = NSAttributedString(string: text, attributes: [
            NSAttributedString.Key(kCTFontAttributeName as String): font,
            NSAttributedString.Key(kCTForegroundColorAttributeName as String): color,
        ])
        if NS.length == 0 { return [] }
        let typesetter = CTTypesetterCreateWithAttributedString(string)
        var at = 0
        var output: [CTLine] = []
        while at < NS.length {
            let count = max(CTTypesetterSuggestLineBreak(typesetter, at, Double(width)),
                            NS.rangeOfComposedCharacterSequence(at: at).length)
            output.append(CTTypesetterCreateLine(typesetter, CFRange(location: at, length: count)))
            at += count
        }
        return output
    }

    func draw(_ line: CTLine, _ x: CGFloat, _ y: CGFloat) {
        context.textPosition = CGPoint(x: x, y: y)
        CTLineDraw(line, context)
    }

    func pageHeader() {
        if page > 0 { footer(); context.endPDFPage() }
        page += 1
        context.beginPDFPage(nil)
        rect(marketColor(0xffffff), x: 0, y: 0, width: size.width, height: size.height)
        let stops: [UInt32] = [0xe8b84a, 0xe8925a, 0xe07070, 0x5e8fd0, 0x5fb0d8, 0x8fc79a]
        let step = contentWidth / CGFloat(stops.count)
        for (i,color) in stops.enumerated() {
            rect(marketColor(color), x: inset + CGFloat(i) * step, y: size.height - 29, width: step, height: 3)
        }
        y = size.height - 48
        if let brand = lines("DVK / МАРКЕТЫ", font: label, color: accent, width: contentWidth).first {
            draw(brand, inset, y)
        }
        y -= page == 1 ? 28 : 19
        let headings = lines(input.title, font: page == 1 ? title : label, color: ink, width: contentWidth)
        for heading in headings { draw(heading, inset, y); y -= page == 1 ? 25 : 14 }
        if page == 1 {
            for sub in lines(input.subtitle, font: regular, color: muted, width: contentWidth) {
                draw(sub, inset, y)
                y -= 13
            }
        }
        y -= 10
    }

    func footer() {
        rect(rule, x: inset, y: 29, width: contentWidth, height: 1)
        if let l = lines("DVK / Маркеты   •   " + String(page), font: small, color: muted, width: contentWidth).first {
            draw(l, inset, 17)
        }
    }

    func header(_ text: String, continued: Bool = false) {
        if let l = lines(text + (continued ? " (продолжение)" : ""), font: label, color: ink, width: contentWidth).first {
            draw(l, inset, y)
        }
        y -= 10
    }

    func widths(_ count: Int) -> [CGFloat] {
        if count == 2 { return [contentWidth * 0.30, contentWidth * 0.70] }
        return Array(repeating: contentWidth / CGFloat(count), count: count)
    }

    func cells(_ values: [String], widths: [CGFloat], heading: Bool) -> [[CTLine]] {
        return zip(values,widths).map { value, width in
            lines(value,font: heading ? label : regular,color: heading ? accent : ink,width: width - 12)
        }
    }

    func height(_ cells: [[CTLine]]) -> CGFloat {
        return CGFloat(max(1, cells.map(\.count).max() ?? 1)) * 13 + 8
    }

    func row(_ value: [[CTLine]], _ widths: [CGFloat], heading: Bool, alternate: Bool) {
        let h = height(value)
        if heading || alternate { rect(paper, x: inset, y: y-h, width: contentWidth, height: h) }
        var x = inset
        for (entries,width) in zip(value,widths) {
            for (index,line) in entries.enumerated() {
                draw(line, x+6, y-14-CGFloat(index)*13)
            }
            x += width
        }
        y -= h
        rect(rule,x:inset,y:y,width:contentWidth,height:0.6)
    }

    func render() {
        pageHeader()
        for section in input.sections where !section.headers.isEmpty {
            let widths = widths(section.headers.count)
            let heading = cells(section.headers,widths:widths,heading:true)
            if y < 85+height(heading) { pageHeader() }
            header(section.name)
            row(heading,widths,heading:true,alternate:false)
            for (index,data) in section.rows.enumerated() {
                let body = cells(data,widths:widths,heading:false)
                if y - height(body) < 38 {
                    pageHeader()
                    header(section.name,continued:true)
                    row(heading,widths,heading:true,alternate:false)
                }
                row(body,widths,heading:false,alternate:index % 2 == 1)
            }
            y -= 20
        }
        footer()
        context.endPDFPage()
        context.closePDF()
    }
}

func marketPDF(_ data: Data) throws -> Data {
    let input = try JSONDecoder().decode(MarketPDFInput.self,from:data)
    let wide = input.sections.contains { $0.headers.count > 6 }
    let size = wide ? CGSize(width:842,height:595) : CGSize(width:595,height:842)
    var media = CGRect(origin:.zero,size:size)
    let bytes = NSMutableData()
    guard let consumer = CGDataConsumer(data:bytes as CFMutableData),
          let ctx = CGContext(consumer:consumer,mediaBox:&media,[kCGPDFContextTitle:input.title] as CFDictionary)
    else { throw CocoaError(.fileWriteUnknown) }
    MarketPDFLayout(input:input,context:ctx,size:size).render()
    return bytes as Data
}
