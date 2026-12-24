import { AxiosError, type AxiosResponse, type InternalAxiosRequestConfig } from 'axios';
import type { TFunction } from 'i18next';
import { describe, expect, it } from 'vitest';

import { formatApiError } from '@/lib/api-error-handler';
import en from '@/i18n/locales/en/history-tools.json';
import it_ from '@/i18n/locales/it/history-tools.json';

import { historyError, retryHistory } from './historyErrors';

const t = ((key: string) => (it_.historyTools.error as Record<string, string>)[key.split('.').pop() ?? '']) as unknown as TFunction;
const refused = (status: number, data?: unknown) =>
    new AxiosError('Request failed', 'X', {} as InternalAxiosRequestConfig, {}, { status, data } as AxiosResponse);

describe('the errors of the history', () => {
    it('are said in the words of the page', () => {
        const e = historyError(refused(500, { code: 'read_failed', error: 'the history could not be read' }), t);
        expect(formatApiError(e).message).toMatch(/^Il server non è riuscito a leggere lo storico/);
    });

    it('stay as they are when the page has no words for them', () => {
        const period = refused(400, { code: 'period', error: 'start: "x" is not a time' }), dropped = new Error('timeout');
        expect(historyError(period, t)).toBe(period);
        expect(historyError(dropped, t)).toBe(dropped);
    });

    it('have the same words in both languages', () => {
        expect(Object.keys(en.historyTools.error)).toEqual(Object.keys(it_.historyTools.error));
    });

    it('are asked about again once, and only when the server said nothing', () => {
        expect(retryHistory(0, new Error('Network Error'))).toBe(true);
        expect(retryHistory(1, new Error('Network Error'))).toBe(false);
        expect(retryHistory(0, refused(500, { code: 'read_failed' }))).toBe(false);
    });
});
