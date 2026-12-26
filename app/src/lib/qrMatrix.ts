import QRCode from "qrcode";

/** Quiet zone the spec asks for, in modules. */
const QUIET = 4;
/** Widest QR that fits the 480 px modal, scrollbar included. */
const MAX_SIDE = 410;
const MAX_MODULE = 5;

export interface QrMatrix {
  svg: string;
  /** Side in CSS px, always a whole number of px per module. */
  side: number;
  /** Modules per side, quiet zone included. */
  modules: number;
}

/**
 * QR drawn module by module instead of scaling a bitmap (#659), at a whole
 * number of pixels per module (#1559). Level M on purpose: with Q a WireGuard
 * profile with a preshared key needs 85 modules plus the quiet zone, and in a
 * 300 px box ZXing, the decoder of the official Android app, does not find it.
 *
 * The colours are fixed because the QR needs dark on light in both themes.
 */
export function qrMatrix(payload: string | undefined): QrMatrix | undefined {
  if (!payload) return undefined;
  let qr: ReturnType<typeof QRCode.create>;
  try {
    qr = QRCode.create(payload, { errorCorrectionLevel: "M" });
  } catch {
    return undefined;
  }
  const { size, data } = qr.modules;
  let path = "";
  for (let row = 0; row < size; row++) {
    for (let col = 0; col < size; col++) {
      if (data[row * size + col]) path += `M${col + QUIET} ${row + QUIET}h1v1h-1z`;
    }
  }
  const modules = size + QUIET * 2;
  const px = Math.max(1, Math.min(MAX_MODULE, Math.floor(MAX_SIDE / modules)));
  const svg =
    `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 ${modules} ${modules}" shape-rendering="crispEdges">` +
    `<rect width="${modules}" height="${modules}" fill="#ffffff"/>` +
    `<path d="${path}" fill="#000000"/>` +
    `</svg>`;
  return { svg, side: modules * px, modules };
}
