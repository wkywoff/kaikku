import { sized } from '../imageproxy.js';
import { recordTypeLabel } from '../format.js';
import { DISPLAY, TEXT, fitText, loadImage, roundedPath, drawArt, drawMark } from '../shareCard.js';
import { ranked, sharesOneCover } from './model.js';

const WIDTH = 360;
const SCALE = 3;
const MAX_HEIGHT_PX = 15000;
const PAD = 20;
const INNER = WIDTH - PAD * 2;
const BG = '#121212';
const INK = '#121212';

const LABEL_W = 52;
const ROW_PAD = 6;
const ROW_W = INNER - LABEL_W - ROW_PAD * 2;
const PER_ROW = 4;
const TILE_GAP = 6;
const TILE = (ROW_W - TILE_GAP * (PER_ROW - 1)) / PER_ROW;
const TILE_TEXT = 7.5;
const TILE_LINE = 9;
const TILE_H = TILE + 4 + TILE_LINE * 2;
const ROW_GAP = 8;
const TIER_MIN = 44;
const TIER_GAP = 2;
const CHIP_H = 18;
const CHIP_PAD = 7;
const CHIP_GAP = 5;
const CHIP_TEXT = 8.5;
const RANK_H = 40;
const RANK_GAP = 4;
const TITLE_SIZE = 22;
const TITLE_LINE = 25;

export function tierlistModel(draft, { username = '', lang = 'ru' } = {}) {
  const withYear = draft.source?.kind !== 'album';
  const sub = (item) => [item.kind === 'release' ? recordTypeLabel(item.recordType, lang) : item.artist, withYear && item.year].filter(Boolean).join(' • ');
  const view = (item) => ({ title: item.title, sub: sub(item), image: item.coverUrl ? sized(item.coverUrl, 200) : null });
  const byId = new Map(draft.items.map((item) => [item.id, item]));
  return {
    title: draft.title,
    username: username ? `@${username}` : '',
    scores: draft.system === 'scores',
    textOnly: sharesOneCover(draft.items),
    tiers: draft.tiers.map((tier) => ({ label: tier.label, color: tier.color, items: tier.items.map((id) => byId.get(id)).filter(Boolean).map(view) })),
    ranked: ranked(draft).map((item) => ({ ...view(item), score: item.score })),
  };
}

export function wrapLines(text, maxWidth, measure, maxLines) {
  const words = String(text ?? '').split(/\s+/).filter(Boolean);
  const lines = [];
  let line = '';
  let i = 0;
  while (i < words.length && lines.length < maxLines) {
    const next = line ? `${line} ${words[i]}` : words[i];
    if (measure(next) <= maxWidth) {
      line = next;
      i++;
    } else if (line) {
      lines.push(line);
      line = '';
    } else {
      const chars = [...words[i]];
      let n = chars.length;
      while (n > 1 && measure(chars.slice(0, n).join('')) > maxWidth) n--;
      lines.push(chars.slice(0, n).join(''));
      words[i] = chars.slice(n).join('');
      if (!words[i]) i++;
    }
  }
  if (line && lines.length < maxLines) lines.push(line);
  if (i < words.length && lines.length) {
    const rest = [lines.pop(), ...words.slice(i)].join(' ');
    lines.push(fitText(rest, maxWidth, measure));
  }
  return lines;
}

export function chipRows(widths, maxWidth, gap) {
  const rows = [];
  let row = [];
  let used = 0;
  widths.forEach((w, i) => {
    const width = Math.min(w, maxWidth);
    if (row.length && used + gap + width > maxWidth) {
      rows.push(row);
      row = [];
      used = 0;
    }
    row.push({ i, x: row.length ? used + gap : 0, width });
    used = row.length > 1 ? used + gap + width : width;
  });
  if (row.length) rows.push(row);
  return rows;
}

const LABEL_SIZES = [18, 14, 11, 9, 7.5, 6];

export function labelSize(label, measureAt) {
  const words = String(label).split(/\s+/).filter(Boolean);
  return LABEL_SIZES.find((px) => words.every((w) => measureAt(px)(w) <= LABEL_W - 6)) || LABEL_SIZES[LABEL_SIZES.length - 1];
}

export function tierHeight(count, textOnly, chipRowCount = 0) {
  if (!count) return TIER_MIN;
  const body = textOnly ? chipRowCount * CHIP_H + (chipRowCount - 1) * CHIP_GAP : Math.ceil(count / PER_ROW) * TILE_H + (Math.ceil(count / PER_ROW) - 1) * ROW_GAP;
  return Math.max(TIER_MIN, body + ROW_PAD * 2);
}

const fontOf = (weight, px, family = TEXT) => `${weight} ${px}px ${family}`;

function layout(ctx, model) {
  const measureWith = (font) => (s) => {
    ctx.font = font;
    return ctx.measureText(s).width;
  };
  const title = wrapLines(model.title, INNER, measureWith(fontOf(800, TITLE_SIZE, DISPLAY)), 2);
  let y = 54 + title.length * TITLE_LINE + 14;
  const blocks = [];
  if (model.scores) {
    model.ranked.forEach((item, i) => {
      blocks.push({ kind: 'rank', item, rank: i + 1, y });
      y += RANK_H + RANK_GAP;
    });
  } else {
    const chipMeasure = measureWith(fontOf(600, CHIP_TEXT));
    for (const tier of model.tiers) {
      const chips = model.textOnly ? chipRows(tier.items.map((item) => chipMeasure(item.title) + CHIP_PAD * 2), ROW_W, CHIP_GAP) : [];
      const h = tierHeight(tier.items.length, model.textOnly, chips.length);
      blocks.push({ kind: 'tier', tier, chips, y, h });
      y += h + TIER_GAP;
    }
  }
  return { title, blocks, height: Math.ceil(y + PAD) };
}

export async function renderTierlist(model) {
  const sample = [model.title, model.username, ...model.tiers.flatMap((t) => [t.label, ...t.items.map((i) => i.title)]), ...model.ranked.flatMap((i) => [i.title, i.sub]), '0123456789'].join(' ');
  const fonts = [fontOf(800, TITLE_SIZE, DISPLAY), fontOf(700, 13, DISPLAY), fontOf(700, 12), fontOf(600, 9), fontOf(400, 9)];
  const covers = model.textOnly ? [] : [...new Set([...model.tiers.flatMap((t) => t.items), ...model.ranked].map((i) => i.image).filter(Boolean))];
  const [images] = await Promise.all([
    Promise.all(covers.map(loadImage)).then((list) => new Map(covers.map((url, i) => [url, list[i]]))),
    Promise.all(fonts.map((f) => document.fonts.load(f, sample).catch(() => {}))),
  ]);

  const canvas = document.createElement('canvas');
  const ctx = canvas.getContext('2d');
  const plan = layout(ctx, model);
  const unit = Math.min(SCALE, MAX_HEIGHT_PX / plan.height);
  canvas.width = Math.round(WIDTH * unit);
  canvas.height = Math.round(plan.height * unit);
  ctx.scale(unit, unit);
  ctx.textBaseline = 'top';

  const font = (weight, px, family = TEXT) => (ctx.font = fontOf(weight, px, family));
  const measure = (s) => ctx.measureText(s).width;
  const text = (s, x, y, maxWidth, align = 'left') => {
    ctx.textAlign = align;
    ctx.fillText(maxWidth ? fitText(s, maxWidth, measure) : s, x, y);
  };
  const fill = (color) => (ctx.fillStyle = color);
  const white = (alpha = 1) => fill(`rgba(255, 255, 255, ${alpha})`);

  fill(BG);
  ctx.fillRect(0, 0, WIDTH, plan.height);
  const glowColor = model.scores ? '#FF4D2E' : model.tiers[0]?.color || '#FF4D2E';
  const glow = ctx.createRadialGradient(WIDTH * 0.2, 0, 0, WIDTH * 0.2, 0, 300);
  glow.addColorStop(0, `${glowColor}55`);
  glow.addColorStop(1, `${glowColor}00`);
  fill(glow);
  ctx.fillRect(0, 0, WIDTH, Math.min(plan.height, 320));

  drawMark(ctx, PAD, PAD, 20);
  white();
  font(700, 13, DISPLAY);
  text('kaikku', PAD + 27, PAD + 3);
  white(0.8);
  font(400, 11);
  text(model.username, WIDTH - PAD, PAD + 4, INNER - 110, 'right');

  white();
  font(800, TITLE_SIZE, DISPLAY);
  plan.title.forEach((line, i) => text(line, PAD, 54 + i * TITLE_LINE));

  for (const block of plan.blocks) {
    if (block.kind === 'rank') drawRank(block);
    else drawTier(block);
  }

  function drawTier({ tier, chips, y, h }) {
    ctx.save();
    roundedPath(ctx, PAD, y, INNER, h, 4);
    ctx.clip();
    white(0.06);
    ctx.fillRect(PAD, y, INNER, h);
    fill(tier.color);
    ctx.fillRect(PAD, y, LABEL_W, h);
    ctx.restore();

    fill(INK);
    const size = labelSize(tier.label, (px) => (s) => (font(800, px, DISPLAY), measure(s)));
    font(800, size, DISPLAY);
    const lines = wrapLines(tier.label, LABEL_W - 6, measure, Math.max(1, Math.floor((h - 6) / (size * 1.15))));
    const lineH = size * 1.15;
    lines.forEach((line, i) => text(line, PAD + LABEL_W / 2, y + h / 2 - (lines.length * lineH) / 2 + i * lineH + size * 0.08, 0, 'center'));

    const left = PAD + LABEL_W + ROW_PAD;
    if (model.textOnly) {
      font(600, CHIP_TEXT);
      const top = y + (h - (chips.length * CHIP_H + (chips.length - 1) * CHIP_GAP)) / 2;
      chips.forEach((row, r) =>
        row.forEach(({ i, x, width }) => {
          const cy = top + r * (CHIP_H + CHIP_GAP);
          white(0.12);
          roundedPath(ctx, left + x, cy, width, CHIP_H, 4);
          ctx.fill();
          white();
          text(tier.items[i].title, left + x + CHIP_PAD, cy + 5, width - CHIP_PAD * 2);
        }),
      );
      return;
    }
    tier.items.forEach((item, i) => {
      const x = left + (i % PER_ROW) * (TILE + TILE_GAP);
      const ty = y + ROW_PAD + Math.floor(i / PER_ROW) * (TILE_H + ROW_GAP);
      drawArt(ctx, images.get(item.image), x, ty, TILE, 4);
      white(0.92);
      font(600, TILE_TEXT);
      wrapLines(item.title, TILE, measure, 2).forEach((line, l) => text(line, x, ty + TILE + 4 + l * TILE_LINE));
    });
  }

  function drawRank({ item, rank, y }) {
    white(0.6);
    font(700, 11);
    text(String(rank), PAD + 9, y + 14, 0, 'center');
    drawArt(ctx, images.get(item.image), PAD + 22, y + 4, 32, 4);
    const textLeft = PAD + 62;
    const textWidth = INNER - 62 - 44;
    white();
    font(700, 12);
    text(item.title, textLeft, y + 7, textWidth);
    white(0.65);
    font(400, 9.5);
    text(item.sub, textLeft, y + 23, textWidth);
    white();
    roundedPath(ctx, WIDTH - PAD - 34, y + 9, 34, 22, 11);
    ctx.fill();
    fill(INK);
    font(800, 12, DISPLAY);
    text(String(item.score), WIDTH - PAD - 17, y + 14, 0, 'center');
  }

  return canvas;
}

export async function tierlistBlob(model) {
  const canvas = await renderTierlist(model);
  return new Promise((resolve, reject) => canvas.toBlob((blob) => (blob ? resolve(blob) : reject(new Error('toBlob failed'))), 'image/png'));
}
