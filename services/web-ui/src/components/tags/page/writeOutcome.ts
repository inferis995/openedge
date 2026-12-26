import axios from 'axios';
import type { TFunction } from 'i18next';
import i18n from '@/i18n';
import { formatApiError } from '@/lib/api-error-handler';
import type { Tag, WriteTagResult } from '@/types';
import { exactText } from './tagValue';

/** What became of a write, for the person who asked for it. */
export interface Outcome {
    tone: 'success' | 'warning' | 'destructive';
    title: string;
    text?: string;
}

const withUnit = (tag: Tag, value: unknown) => [exactText(tag, value), typeof value === 'number' ? tag.eu_unit : ''].filter(Boolean).join(' ');

/** The device said yes, or said nothing in time. */
export function answered(t: TFunction, tag: Tag, r: WriteTagResult, released = false): Outcome {
    if (!r.confirmed) return { tone: 'warning', title: t('tagWrite.unconfirmed_title'), text: t('tagWrite.unconfirmed_text') };
    if (released) return { tone: 'success', title: t('tagWrite.released_title'), text: t('tagWrite.released_text') };
    const back = r.read_back;
    return {
        tone: 'success', title: t('tagWrite.confirmed_title'),
        text: back === undefined || back === null ? t('tagWrite.confirmed_blind') : t('tagWrite.confirmed_now', { value: withUnit(tag, back) }),
    };
}

/** What the title says in full: the server's own words would only repeat it. */
const SAID_BY_THE_TITLE = ['read_only', 'write_admin_only', 'signature_required'];

/** The write was refused, and by whom. No answer at all is not a refusal: the value may have got there. */
export function refused(t: TFunction, err: unknown): Outcome {
    if (axios.isAxiosError(err) && !err.response) return answered(t, {} as Tag, { confirmed: false });
    const { message, code } = formatApiError(err);
    const interlock = axios.isAxiosError<{ interlock?: string; condition?: string; reason?: string }>(err) ? err.response?.data : undefined;
    return {
        tone: 'destructive',
        title: code && i18n.exists(`tagWrite.refused.${code}`) ? t(`tagWrite.refused.${code}`) : t('tagWrite.refused.title'),
        text: interlock?.interlock ? [interlock.interlock, interlock.reason || interlock.condition].filter(Boolean).join(': ')
            : SAID_BY_THE_TITLE.includes(code ?? '') ? undefined : message,
    };
}
