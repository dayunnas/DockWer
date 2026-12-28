#!/usr/bin/env node
/**
 * DockWer original brand generator.
 * Draws a harbour-beacon "W" badge and a custom DockWer wordmark from scratch,
 * then exports every PNG the web client expects (including the hashed names).
 */
import fs from 'node:fs';
import path from 'node:path';
import opentype from 'opentype.js';
import sharp from 'sharp';

const root = path.resolve('.');
const brandDir = path.join(root, 'brand');
const publicDir = path.join(root, 'public');
fs.mkdirSync(brandDir, { recursive: true });

const fontCandidates = [
  'C:/Windows/Fonts/segoeuib.ttf',
  '/usr/share/fonts/truetype/dejavu/DejaVuSans-Bold.ttf',
  '/usr/share/fonts/truetype/liberation2/LiberationSans-Bold.ttf',
];
const fontFile = fontCandidates.find((f) => fs.existsSync(f));
if (!fontFile) throw new Error('No bold sans font found for wordmark generation');
const font = opentype.loadSync(fontFile);

const W = 6398;
const H = 1300;
const icon = {
  light: { bg1: '#062033', bg2: '#0B4A5C', bg3: '#0E7490' },
  dark: { bg1: '#062033', bg2: '#0B4A5C', bg3: '#0F766E' },
};

function iconMarkup(scale = 4.6, x = 42, y = 56) {
  return `
  <g transform="translate(${x} ${y}) scale(${scale})">
    <rect x="0" y="0" width="256" height="256" rx="64" fill="url(#badgeBg)"/>
    <rect x="5" y="5" width="246" height="246" rx="59" fill="none" stroke="#FFFFFF" stroke-opacity=".16" stroke-width="2"/>
    <circle cx="128" cy="128" r="102" fill="none" stroke="#99F6E4" stroke-opacity=".10" stroke-width="2" stroke-dasharray="4 10"/>
    <path d="M43 84 C 82 66, 101 102, 128 86 S 176 66, 213 84" fill="none" stroke="#67E8F9" stroke-opacity=".15" stroke-width="3" stroke-linecap="round"/>
    <path d="M58 88 L 94 180 L 128 124 L 162 180 L 198 88" fill="none" stroke="url(#wGrad)" stroke-width="26" stroke-linecap="round" stroke-linejoin="round"/>
    <circle cx="128" cy="124" r="10" fill="#FBBF24" stroke="#082F49" stroke-width="5"/>
    <path d="M128 20 L143 44 L128 68 L113 44 Z" fill="#FBBF24"/>
    <path d="M128 32 L135 44 L128 56 L121 44 Z" fill="#FEF3C7"/>
    <path d="M55 211 C 78 199, 101 223, 128 211 S 178 199, 201 211" fill="none" stroke="#FBBF24" stroke-width="7" stroke-linecap="round"/>
    <path d="M74 229 C 92 221, 108 237, 128 229 S 164 221, 182 229" fill="none" stroke="#5EEAD4" stroke-opacity=".7" stroke-width="4.5" stroke-linecap="round"/>
  </g>`;
}

function defs(theme) {
  const c = icon[theme];
  const w1 = theme === 'dark' ? '#A7F3D0' : '#5EEAD4';
  const w2 = theme === 'dark' ? '#38BDF8' : '#22D3EE';
  const tg1 = theme === 'dark' ? '#5EEAD4' : '#0F766E';
  const tg2 = theme === 'dark' ? '#60A5FA' : '#1D4ED8';
  return `
  <defs>
    <linearGradient id="badgeBg" x1="0" y1="0" x2="1" y2="1">
      <stop offset="0" stop-color="${c.bg1}"/><stop offset=".55" stop-color="${c.bg2}"/><stop offset="1" stop-color="${c.bg3}"/>
    </linearGradient>
    <linearGradient id="wGrad" x1="0" y1="0" x2="1" y2="1">
      <stop offset="0" stop-color="${w1}"/><stop offset="1" stop-color="${w2}"/>
    </linearGradient>
    <linearGradient id="wordGrad" x1="0" y1="0" x2="1" y2="0">
      <stop offset="0" stop-color="${tg1}"/><stop offset="1" stop-color="${tg2}"/>
    </linearGradient>
  </defs>`;
}

function iconOnlySVG(theme) {
  return `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 256 256" width="1024" height="1024">${defs(theme)}${iconMarkup(1, 0, 0)}</svg>`;
}

function wordmarkSVG(theme) {
  const dockColor = theme === 'dark' ? '#F8FAFC' : '#0B1F33';
  const fontSize = 1000;
  const dock = font.getPath('Dock', 0, 0, fontSize, { kerning: true });
  const dockWidth = font.getAdvanceWidth('Dock', fontSize, { kerning: true });
  const kGlyph = font.charToGlyph('k');
  const wGlyph = font.charToGlyph('W');
  const kern = font.getKerningValue(kGlyph, wGlyph) * (fontSize / font.unitsPerEm);
  const werStart = dockWidth + kern;
  const wer = font.getPath('Wer', werStart, 0, fontSize, { kerning: true });
  const totalWidth = werStart + font.getAdvanceWidth('Wer', fontSize, { kerning: true });
  const targetWidth = 5010;
  const scale = targetWidth / totalWidth;
  const full = font.getPath('DockWer', 0, 0, fontSize, { kerning: true });
  const bb = full.getBoundingBox();
  const textHeight = (bb.y2 - bb.y1) * scale;
  const startX = 1248;
  const baseline = (H - textHeight) / 2 - bb.y1 * scale - 8;

  return `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 ${W} ${H}" width="${W}" height="${H}">
  ${defs(theme)}
  ${iconMarkup(4.6, 42, 60)}
  <g transform="translate(${startX} ${baseline}) scale(${scale})">
    <path d="${dock.toPathData(2)}" fill="${dockColor}"/>
    <path d="${wer.toPathData(2)}" fill="url(#wordGrad)"/>
  </g>
</svg>`;
}

async function writePNG(svg, out, width, height) {
  const img = sharp(Buffer.from(svg));
  if (width && height) img.resize(width, height, { fit: 'fill' });
  await img.png({ compressionLevel: 9 }).toFile(out);
}

const logoSVG = wordmarkSVG('light');
const logoDarkSVG = wordmarkSVG('dark');
fs.writeFileSync(path.join(brandDir, 'dockwer-logo.svg'), logoSVG);
fs.writeFileSync(path.join(brandDir, 'dockwer-logo-dark.svg'), logoDarkSVG);
fs.writeFileSync(path.join(brandDir, 'dockwer-icon.svg'), iconOnlySVG('dark'));

// Brand source exports
await writePNG(logoSVG, path.join(brandDir, 'logo-light.png'), W, H);
await writePNG(logoDarkSVG, path.join(brandDir, 'logo-dark.png'), W, H);
await writePNG(iconOnlySVG('dark'), path.join(brandDir, 'favicon.png'), 1024, 1024);
await writePNG(iconOnlySVG('dark'), path.join(brandDir, 'apple-touch-icon.png'), 1024, 1024);

// Drop-in replacements for the compiled web client (same filenames & dimensions)
const assetDir = path.join(publicDir, 'assets');
await writePNG(logoSVG, path.join(assetDir, 'logo-light-Cq_ETfZI.png'), W, H);
await writePNG(logoDarkSVG, path.join(assetDir, 'logo-dark-CMYIzqjh.png'), W, H);
await writePNG(iconOnlySVG('dark'), path.join(assetDir, 'favicon-CZaGVrKW.png'), 993, 993);
await writePNG(iconOnlySVG('dark'), path.join(assetDir, 'apple-touch-icon-_jMz4hz_.png'), 976, 976);
await writePNG(iconOnlySVG('dark'), path.join(publicDir, 'favicon.png'), 993, 993);
await writePNG(iconOnlySVG('dark'), path.join(publicDir, 'apple-touch-icon.png'), 976, 976);

console.log('[logo] wrote DockWer brand assets to brand/ and public/');
