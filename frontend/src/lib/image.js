const MAX_BYTES = 1024 * 1024;
const MAX_HEADER_BYTES = 2 * 1024 * 1024;
const QUALITIES = [0.9, 0.8, 0.7, 0.6];

export const HEADER_WIDTH = 2660;
export const HEADER_HEIGHT = 1140;
export const HEADER_MIN_WIDTH = 1500;
export const HEADER_MIN_HEIGHT = 640;
const HEADER_RATIO = HEADER_WIDTH / HEADER_HEIGHT;

async function jpegUnder(canvas, maxBytes) {
  for (const quality of QUALITIES) {
    const blob = await new Promise((resolve) => canvas.toBlob(resolve, 'image/jpeg', quality));
    if (blob && blob.size <= maxBytes) return blob;
  }
  throw new Error('image too large');
}

export function headerFit(width, height) {
  const ratio = width / height;
  return {
    small: width < HEADER_MIN_WIDTH || height < HEADER_MIN_HEIGHT,
    shape: ratio < HEADER_RATIO * 0.75 || ratio > HEADER_RATIO * 1.35,
  };
}

export async function toHeaderJpeg(file) {
  const bitmap = await createImageBitmap(file);
  const { width, height } = bitmap;
  const scale = Math.min(1, HEADER_WIDTH / width, 2048 / height);
  const canvas = document.createElement('canvas');
  canvas.width = Math.round(width * scale);
  canvas.height = Math.round(height * scale);
  canvas.getContext('2d').drawImage(bitmap, 0, 0, canvas.width, canvas.height);
  bitmap.close?.();
  return { blob: await jpegUnder(canvas, MAX_HEADER_BYTES), width, height };
}

export async function toSquareJpeg(file, maxSize = 1000) {
  const bitmap = await createImageBitmap(file);
  const side = Math.min(bitmap.width, bitmap.height);
  const size = Math.min(maxSize, side);
  const canvas = document.createElement('canvas');
  canvas.width = size;
  canvas.height = size;
  const ctx = canvas.getContext('2d');
  ctx.drawImage(bitmap, (bitmap.width - side) / 2, (bitmap.height - side) / 2, side, side, 0, 0, size, size);
  bitmap.close?.();

  return jpegUnder(canvas, MAX_BYTES);
}
