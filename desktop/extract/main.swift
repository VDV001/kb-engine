// kb-extract - <pdf|png|jpg|…> — текст PDF или картинки из stdin в stdout, для поиска по файлам
// окна kb-desktop. Только фреймворки macOS (PDFKit, Vision, ImageIO): ставить
// ничего не нужно, сторонних программ нет (решение владельца 03.11.2026).
//
// PDF с текстовым слоем отдает его как есть; PDF без текста (скан) и картинки
// распознаются Vision на русском и английском. Коды выхода: 0 — текст в stdout
// (возможно пустой: на картинке нет надписей), 2 — файл не открылся.
//
// Файл приходит содержимым в stdin, а не путем: его открыло окно через
// os.Root, и помощник не может уйти по симлинку за пределы папок поиска.
import Foundation
import PDFKit
import Vision

// maxOCRPages — сколько страниц скана распознается: толстый скан не держит
// проход окна, а начало документа обычно и есть то, что ищут.
let maxOCRPages = 30
// minTextPerPage — меньше символов на страницу значит, что текстового слоя
// нет (скан с номером страницы или колонтитулом).
let minTextPerPage = 20

func ocr(_ image: CGImage) throws -> String {
    let req = VNRecognizeTextRequest()
    req.recognitionLevel = .accurate
    req.recognitionLanguages = ["ru-RU", "en-US"]
    req.usesLanguageCorrection = true
    try VNImageRequestHandler(cgImage: image).perform([req])
    return (req.results ?? []).compactMap { $0.topCandidates(1).first?.string }.joined(separator: "\n")
}

// render draws a PDF page at twice its size: мелкий шрифт скана Vision на
// исходном масштабе читает с ошибками.
func render(_ page: PDFPage) -> CGContext? {
    let box = page.bounds(for: .mediaBox)
    let scale: CGFloat = 2
    let scaledWidth = box.width * scale, scaledHeight = box.height * scale
    guard scaledWidth.isFinite, scaledHeight.isFinite,
          scaledWidth > 0, scaledWidth <= 8000, scaledHeight > 0, scaledHeight <= 8000
    else { return nil }
    let w = Int(scaledWidth), h = Int(scaledHeight)
    guard w > 0, h > 0,
          let ctx = CGContext(data: nil, width: w, height: h, bitsPerComponent: 8, bytesPerRow: 0,
                              space: CGColorSpaceCreateDeviceRGB(), bitmapInfo: CGBitmapInfo.byteOrder32Big.rawValue | CGImageAlphaInfo.noneSkipLast.rawValue)
    else { return nil }
    ctx.setFillColor(CGColor(red: 1, green: 1, blue: 1, alpha: 1))
    ctx.fill(CGRect(x: 0, y: 0, width: w, height: h))
    ctx.scaleBy(x: scale, y: scale)
    page.draw(with: .mediaBox, to: ctx)
    return ctx
}

// The bitmap is RGB with a skipped fourth byte. Check every pixel to keep
// small marks and thin lines eligible for OCR.
func isWhite(_ context: CGContext) -> Bool {
    guard let pixels = context.data else { return false }
    for row in 0..<context.height {
        let line = pixels.advanced(by: row * context.bytesPerRow).assumingMemoryBound(to: UInt32.self)
        for column in 0..<context.width {
            if UInt32(bigEndian: line[column]) & 0xffffff00 != 0xffffff00 { return false }
        }
    }
    return true
}

func pdfText(_ data: Data) throws -> String? {
    guard let doc = PDFDocument(data: data), !doc.isLocked else { return nil }
    let text = doc.string ?? ""
    if text.trimmingCharacters(in: .whitespacesAndNewlines).count >= minTextPerPage * max(doc.pageCount, 1) {
        return text
    }
    var pages: [String] = []
    for i in 0..<min(doc.pageCount, maxOCRPages) {
        if let page = doc.page(at: i), let image = render(page)?.makeImage() {
            pages.append(try ocr(image))
        }
    }
    return pages.joined(separator: "\n\u{0C}")
}

func imageText(_ data: Data) throws -> String? {
    guard let src = CGImageSourceCreateWithData(data as CFData, nil),
          let image = CGImageSourceCreateImageAtIndex(src, 0, nil) else { return nil }
    return try ocr(image)
}

struct PageResult: Encodable {
    let page: Int
    let pages: Int
    let status: String
    let text: String
}

func pdfPage(_ data: Data, number: Int) throws -> PageResult {
    guard let document = PDFDocument(data: data), !document.isLocked else { exit(2) }
    guard (1...max(document.pageCount, 1)).contains(number), number <= document.pageCount else { exit(4) }
    guard let page = document.page(at: number - 1) else {
        return PageResult(page: number, pages: document.pageCount, status: "partial", text: "")
    }
    let layer = (page.string ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
    var text = layer
    var status = layer.isEmpty ? "partial" : "text"
    if layer.count < minTextPerPage {
        guard let context = render(page) else {
            return PageResult(page: number, pages: document.pageCount, status: layer.isEmpty ? "partial" : "text", text: layer)
        }
        if layer.isEmpty && isWhite(context) {
            return PageResult(page: number, pages: document.pageCount, status: "empty", text: "")
        }
        guard let image = context.makeImage() else {
            return PageResult(page: number, pages: document.pageCount, status: layer.isEmpty ? "partial" : "text", text: layer)
        }
        do {
            let recognized = try ocr(image)
            if recognized.count > layer.count {
                text = recognized
                status = "ocr"
            }
        } catch {
            status = "partial"
        }
    }
    if text.utf8.count > 240_000 {
        text = String(decoding: text.utf8.prefix(240_000), as: UTF8.self)
        status = "partial"
    }
    return PageResult(page: number, pages: document.pageCount, status: status, text: text)
}

let args = CommandLine.arguments
if args.count == 3 && args[1] == "-" && args[2] == "market-pdf" {
    do {
        let data = FileHandle.standardInput.readDataToEndOfFile()
        FileHandle.standardOutput.write(try marketPDF(data))
        exit(0)
    } catch {
        FileHandle.standardError.write(Data("kb-extract: PDF could not be generated\n".utf8))
        exit(1)
    }
}
let pageMode = args.count == 4 && args[1] == "-" && args[2] == "pdf-page"
guard pageMode || (args.count == 3 && args[1] == "-") else {
    FileHandle.standardError.write("usage: kb-extract - <pdf|png|jpg|...> or - pdf-page <page> < file\n".data(using: .utf8)!)
    exit(64)
}
let data = FileHandle.standardInput.readDataToEndOfFile()
do {
    if pageMode {
        guard let number = Int(args[3]), number > 0 else { exit(4) }
        let page = try pdfPage(data, number: number)
        FileHandle.standardOutput.write(try JSONEncoder().encode(page))
    } else {
        let text = args[2].lowercased() == "pdf" ? try pdfText(data) : try imageText(data)
        guard let text else { exit(2) }
        FileHandle.standardOutput.write(text.data(using: .utf8)!)
    }
} catch {
    FileHandle.standardError.write("kb-extract: \(error)\n".data(using: .utf8)!)
    exit(1)
}
