import { afterEach, describe, expect, it } from 'vitest';
import type { InternalAxiosRequestConfig } from 'axios';
import api from './client';
import { cmmsApi } from './buildings';
import { qualityApi } from './qualityNc';

// The client sends JSON by default, and axios writes a form as JSON when the
// request says so: the server would find no file in it.
describe('photos and attachments', () => {
    const adapter = api.defaults.adapter;
    afterEach(() => { api.defaults.adapter = adapter; });

    const sent = async (send: () => Promise<unknown>) => {
        let request: InternalAxiosRequestConfig | undefined;
        api.defaults.adapter = async (config) => { request = config; return { data: {}, status: 201, statusText: '', headers: {}, config }; };
        await send();
        return request?.data as unknown;
    };
    const file = new File(['x'], 'photo.jpg', { type: 'image/jpeg' });

    it('a photo of a work order travels as a form', async () => {
        const data = await sent(() => cmmsApi.addPhoto(1, file));
        expect(data).toBeInstanceOf(FormData);
        expect((data as FormData).get('photo')).toBeInstanceOf(File);
    });

    it('an attachment of a non-conformity too', async () => {
        const data = await sent(() => qualityApi.attach('/nc/1', file));
        expect(data).toBeInstanceOf(FormData);
        expect((data as FormData).get('file')).toBeInstanceOf(File);
    });
});
