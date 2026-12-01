// Локальная очередь хранит незагруженные части и метаданные зашифрованными.
// После каждого подтверждённого куска приложение сохраняет контрольную точку.
import { seal, sealFile, openFile, MAX_FILE_PLAIN, MAX_MESSAGE_PLAIN } from "./crypto.js";
import { b64, pieceBounds } from "./state.js";

const encode = (value) => new TextEncoder().encode(JSON.stringify(value));

function withRefs(payload, refs) {
  return payload.attach
    ? { ...payload, attach: { ...payload.attach, pieces: refs } }
    : { ...payload, file: refs[0] };
}

export async function stageUpload(pair, payload, data) {
  const bounds = pieceBounds(data.length, MAX_FILE_PLAIN);
  if (!bounds.length) throw new Error("Пустой файл.");
  if (!payload.attach && bounds.length !== 1) throw new Error("Запись превышает предел одного голосового сообщения.");
  const sample = { id: "x".repeat(32), sha256: "x".repeat(64), size: MAX_FILE_PLAIN + 33 };
  if (encode(withRefs(payload, bounds.map(() => sample))).length > MAX_MESSAGE_PLAIN) {
    throw new Error("Сократите текст вопроса перед отправкой файла.");
  }
  const meta = await sealFile(pair, encode(payload));
  const parts = [];
  for (const [start, end] of bounds) parts.push(await sealFile(pair, data.subarray(start, end)));
  return { meta, parts, refs: [] };
}

export async function uploadNext(upload, putPiece) {
  const [part, ...parts] = upload.parts;
  const ref = await putPiece(part);
  return { ...upload, parts, refs: [...upload.refs, ref] };
}

export async function finishUpload(pair, sender, item) {
  const { meta, refs } = item.upload;
  const payload = JSON.parse(new TextDecoder().decode(await openFile(pair, meta)));
  return b64(await seal(pair, { chat: item.chat, from: "phone", sender, counter: item.counter }, encode(withRefs(payload, refs))));
}
