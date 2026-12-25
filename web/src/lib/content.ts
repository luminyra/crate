// What a content type is, in the words of the console: names has the keys of
// the locales under types.

// families are those that files are narrowed to: the part of a content type
// before the slash, as crate's list takes it.
export const families = ["image", "video", "audio", "application", "text"] as const;
export type Family = (typeof families)[number];

export function familyOf(type: string): Family | undefined {
  const family = type.split("/")[0];
  return families.find((f) => f === family);
}

const names: Record<string, string> = {
  "image/jpeg": "jpeg",
  "image/png": "png",
  "image/webp": "webp",
  "image/gif": "gif",
  "image/avif": "avif",
  "image/heic": "heic",
  "video/mp4": "mp4",
  "video/quicktime": "mov",
  "video/webm": "webm",
  "audio/mpeg": "mp3",
  "audio/mp4": "m4a",
  "audio/wav": "wav",
  "audio/ogg": "ogg",
  "application/pdf": "pdf",
  "application/zip": "zip",
  "application/msword": "word",
  "application/vnd.openxmlformats-officedocument.wordprocessingml.document": "word",
  "application/vnd.ms-excel": "excel",
  "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet": "excel",
  "application/vnd.ms-powerpoint": "powerpoint",
  "application/vnd.openxmlformats-officedocument.presentationml.presentation": "powerpoint",
  "text/csv": "csv",
  "text/plain": "plain",
};

// nameKey is the key of a content type's name, or undefined for one that the
// console calls by itself. A parameter, such as charset, does not change it.
export function nameKey(type: string): string | undefined {
  const bare = type.split(";")[0].trim().toLowerCase();
  return Object.hasOwn(names, bare) ? names[bare] : undefined;
}

// Images that every browser draws.
const drawn = new Set(["image/jpeg", "image/png", "image/webp", "image/gif", "image/avif"]);

// shownAs says how a browser shows a file: an image in the page, others in a
// tab of their own, and the rest not at all, as the storage has it saved.
export function shownAs(type: string): "image" | "tab" | "none" {
  if (drawn.has(type)) return "image";
  return type === "application/pdf" || ["image", "video", "audio"].includes(familyOf(type) ?? "") ? "tab" : "none";
}
