import type { Gs1Label } from '@/api/gs1';
import { escapeHtml } from '@/lib/escape-html';

/**
 * Prints a GS1 label from a hidden frame: the QR code, the GS1-128 barcode
 * when the data fits one, and the human readable text under them. The
 * images are the server's PNG data URLs; every text is escaped.
 */
export function printLabel(label: Gs1Label, title: string, lines: string[]): void {
    const frame = document.createElement('iframe');
    frame.setAttribute('aria-hidden', 'true');
    frame.style.cssText = 'position:fixed;right:0;bottom:0;width:0;height:0;border:0';
    document.body.appendChild(frame);
    const doc = frame.contentDocument;
    const win = frame.contentWindow;
    if (!doc || !win) {
        frame.remove();
        return;
    }
    const img = (src: string | undefined, cls: string) =>
        src && src.startsWith('data:image/png;base64,') ? `<img class="${cls}" src="${src}" alt="">` : '';
    doc.open();
    doc.write(`<!DOCTYPE html><html><head><meta charset="utf-8"><title>${escapeHtml(title)}</title><style>
        @page { size: 100mm 60mm; margin: 3mm; }
        /* design-ok: ink on paper */
        body { font-family: Arial, Helvetica, sans-serif; margin: 0; color: #000; }
        .label { display: flex; gap: 4mm; align-items: flex-start; }
        .qr { width: 32mm; height: 32mm; image-rendering: pixelated; }
        .lin { width: 90mm; height: 16mm; image-rendering: pixelated; margin-top: 2mm; }
        h1 { font-size: 11pt; margin: 0 0 1mm; }
        p { font-size: 8pt; margin: 0 0 0.6mm; }
        .hri { font-family: "Courier New", monospace; font-size: 8pt; margin-top: 1mm; word-break: break-all; }
    </style></head><body>
        <div class="label">${img(label.qr_png, 'qr')}<div><h1>${escapeHtml(title)}</h1>${lines.map((l) => `<p>${escapeHtml(l)}</p>`).join('')}</div></div>
        ${img(label.gs1_128_png, 'lin')}
        <div class="hri">${escapeHtml(label.hri)}</div>
    </body></html>`);
    doc.close();
    const done = () => setTimeout(() => frame.remove(), 1000);
    win.addEventListener('afterprint', done);
    setTimeout(() => { win.focus(); win.print(); }, 250);
}
