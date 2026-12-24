import { AxiosError, AxiosHeaders, type AxiosAdapter, type AxiosResponse, type InternalAxiosRequestConfig } from 'axios';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { formatApiError } from '@/lib/api-error-handler';
import api from './client';

const usual = api.defaults.adapter;
afterEach(() => { api.defaults.adapter = usual; vi.restoreAllMocks(); });

describe('files from the server', () => {
    it('have no limit of time, unless the call gives one; everything else has', async () => {
        const seen: (number | undefined)[] = [];
        const adapter: AxiosAdapter = async (config) => {
            seen.push(config.timeout);
            return { data: new Blob(), status: 200, statusText: '', headers: {}, config } as AxiosResponse;
        };
        api.defaults.adapter = adapter;
        await api.get('/reports/alarms.csv', { responseType: 'blob' });
        await api.get('/reports/alarms.csv', { responseType: 'blob', timeout: 5000 });
        await api.get('/sites');
        expect(seen).toEqual([0, 5000, 10_000]);
    });
    it('that are refused say why', async () => {
        vi.spyOn(console, 'error').mockImplementation(() => {});
        const refusal = (body: string, type: string, status: number) => async (config: InternalAxiosRequestConfig) => {
            throw new AxiosError('refused', 'ERR', config, null, { status, statusText: '', headers: new AxiosHeaders(), config, data: new Blob([body], { type }) } as AxiosResponse);
        };
        api.defaults.adapter = refusal('{"error":"range cannot exceed 90 days"}', 'application/json; charset=utf-8', 400);
        const e = await api.get('/reports/alarms.csv', { responseType: 'blob' }).catch((x: unknown) => x);
        expect(formatApiError(e)).toEqual({ message: 'range cannot exceed 90 days', status: 400 });
        // The page of a proxy in front of the server is not a reason.
        api.defaults.adapter = refusal('<html>Bad gateway</html>', 'text/html', 502);
        const p = await api.get('/reports/alarms.csv', { responseType: 'blob' }).catch((x: unknown) => x);
        expect(formatApiError(p).status).toBe(502);
        expect(formatApiError(p).message).not.toContain('html');
    });
});
