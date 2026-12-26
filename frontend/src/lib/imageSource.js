export function httpLink(text) {
  const value = String(text || '').trim();
  if (!value || /\s/.test(value)) return null;
  try {
    const url = new URL(value);
    return url.protocol === 'http:' || url.protocol === 'https:' ? url.href : null;
  } catch {
    return null;
  }
}

export function imageFromTransfer(data) {
  if (!data) return null;
  for (const item of data.items || []) {
    if (item.kind === 'file' && item.type.startsWith('image/')) {
      const file = item.getAsFile();
      if (file) return file;
    }
  }
  for (const file of data.files || []) {
    if (file.type.startsWith('image/')) return file;
  }
  return null;
}

export function pastedImage(data, intoTextField) {
  const text = data?.getData('text/plain') || '';
  const image = imageFromTransfer(data);
  const textIsTheFile = !!image?.name && text.includes(image.name);
  if (intoTextField && text.trim() && !textIsTheFile) return {};
  if (image) return { image };
  return intoTextField ? {} : { link: httpLink(text) };
}

export function isTextField(el) {
  if (!el) return false;
  if (el.isContentEditable) return true;
  if (el.tagName === 'TEXTAREA') return !el.readOnly;
  if (el.tagName !== 'INPUT') return false;
  return !el.readOnly && !['button', 'checkbox', 'radio', 'range', 'file', 'submit', 'reset', 'color', 'image'].includes(el.type);
}

export async function readClipboard(clipboard) {
  if (!clipboard?.read && !clipboard?.readText) return { unsupported: true };
  try {
    if (clipboard.read) {
      const items = await clipboard.read();
      let text = '';
      for (const item of items) {
        const type = item.types.find((t) => t.startsWith('image/'));
        if (type) return { image: await item.getType(type) };
        if (!text && item.types.includes('text/plain')) text = await (await item.getType('text/plain')).text();
      }
      const link = httpLink(text);
      return link ? { link } : { empty: true };
    }
    const link = httpLink(await clipboard.readText());
    return link ? { link } : { empty: true };
  } catch {
    return { unsupported: true };
  }
}

const LINK_ERRORS = { 400: 'image.linkRefused', 413: 'image.linkTooBig', 415: 'image.linkNotImage', 504: 'image.linkSlow' };

export function linkErrorKey(err) {
  return LINK_ERRORS[err?.status] || 'image.linkFailed';
}
