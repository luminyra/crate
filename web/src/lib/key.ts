// A file's key is <uploader>/<random>, as crate makes it; an uploader is the ID
// of a user or machine of ward's, or backend.

const plain = /^[A-Za-z0-9._-]{1,128}$/;

// isTerm says whether text can name a purpose, a smaller version or an app.
export const isTerm = (text: string) => text.length <= 64 && plain.test(text) && text !== "." && text !== "..";

// partsOf is the uploader and the random part of a whole key, or null for what
// is none. The random part has 26 characters: a shorter one is still being
// typed.
export function partsOf(text: string): { uploader: string; name: string } | null {
  const [uploader, name, ...rest] = text.trim().split("/");
  return !rest.length && plain.test(uploader) && !!name && name.length >= 16 && plain.test(name) ? { uploader, name } : null;
}

// isUploader says whether text may be the ID of one who uploads.
export const isUploader = (text: string) => plain.test(text.trim());

// short is an ID in little room: its start and its end, as IDs made at about
// the same time start alike.
export const short = (id: string) => (id.length > 18 ? `${id.slice(0, 8)}…${id.slice(-6)}` : id);
