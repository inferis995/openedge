import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import type { TFunction } from 'i18next';
import { errorMessage } from '@/lib/waterForm';

// What every discovery panel keeps the same way: the scan's state, and what
// the last action came to.

export interface PanelProps {
    gatewayId: number;
    gatewayName: string;
    open: boolean;
    onClose: () => void;
}

export interface ScanInfo {
    status: string;
    finished_at?: string | null;
    error?: string | null;
}

export const scanRunning = (status?: string | null) => status === 'requested' || status === 'running';

export interface Notice {
    ok: boolean;
    text: string;
}

export interface ImportOutcome {
    created: number;
    skipped: number;
    errors?: string[] | null;
}

/** What the last action came to, said at the bottom of the panel. */
export function useNotice() {
    const { t } = useTranslation();
    const [notice, setNotice] = useState<Notice | null>(null);
    return {
        notice,
        clear: () => setNotice(null),
        say: (text: string) => setNotice({ ok: true, text }),
        fail: (e: unknown) => setNotice({ ok: false, text: errorMessage(e) }),
        imported: (r: ImportOutcome) => {
            const text = [
                t('gatewaysPage.scan.created', { count: r.created }),
                r.skipped > 0 && t('gatewaysPage.scan.skipped', { count: r.skipped }),
                r.errors?.length && r.errors.join('; '),
            ].filter(Boolean).join(' ');
            setNotice({ ok: !r.errors?.length, text });
        },
    };
}

export type NoticeState = ReturnType<typeof useNotice>;

/** "9 valori, 2 già tag": nothing about tags while there are none. */
export const withTags = (text: string, tags: number, t: TFunction): string =>
    (tags > 0 ? `${text}, ${t('gatewaysPage.scan.tags', { count: tags })}` : text);

/** Drivers hand some figures over as text: the number, when it is one. */
export function numeric(s: string): number | string {
    return /^-?(0|[1-9]\d{0,14})(\.\d+)?$/.test(s) ? Number(s) : s;
}

/** Date and time in the language in use: "24 dic, 10:32". */
export function shortTime(at: string | null | undefined, lang: string): string {
    if (!at) return '–';
    return new Date(at).toLocaleString(lang, { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' });
}
