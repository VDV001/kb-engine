// Локальная очередь сохраняет все зашифрованные части до сборки сообщения.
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

// На сервере части живут два дня (deploy/yandex/deploy.sh). Запас в сутки
// оставляет время получателю. При долгой паузе загружаем весь набор заново.
const checkpointAge = 24 * 60 * 60 * 1000;

export function refreshUpload(upload, now = Date.now()) {
  if (upload.startedAt == null || (now >= upload.startedAt && now - upload.startedAt < checkpointAge)) return upload;
  const sentParts = upload.sentParts || [];
  const reusableLegacyRefs = upload.refs.length - sentParts.length;
  return {
    ...upload, startedAt: null, sentParts: [],
    parts: [...sentParts, ...upload.parts], refs: upload.refs.slice(0, reusableLegacyRefs),
  };
}

export async function uploadNext(upload, putPiece, now = Date.now()) {
  const current = refreshUpload(upload, now);
  const [part, ...parts] = current.parts;
  const ref = await putPiece(part);
  return {
    ...current, startedAt: current.startedAt ?? now, parts,
    sentParts: [...(current.sentParts || []), part], refs: [...current.refs, ref],
  };
}

export async function finishUpload(pair, sender, item, hasPiece) {
  const { meta, refs, sentParts = [] } = item.upload;
  // В старых очередях уже загруженные байты выброшены. Если хотя бы одна
  // такая ссылка исчезла, просим приложить файл снова до отправки вопроса.
  for (const ref of refs.slice(0, refs.length - sentParts.length)) {
    if (!await hasPiece(ref.id)) {
      throw Object.assign(new Error("Часть вложения больше не хранится на сервере. Приложите файл снова."), { permanent: true });
    }
  }
  const payload = JSON.parse(new TextDecoder().decode(await openFile(pair, meta)));
  return b64(await seal(pair, { chat: item.chat, from: "phone", sender, counter: item.counter }, encode(withRefs(payload, refs))));
}
