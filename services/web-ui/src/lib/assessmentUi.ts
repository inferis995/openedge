// Downloads of the assessment pages.
import { saveBlob } from '@/lib/download';
import { showApiError } from '@/lib/api-error-handler';

/** Downloads a report or an export. */
export async function download(get: () => Promise<Blob>, name: string, failed: string) {
    try {
        saveBlob(await get(), name);
    } catch (e) {
        showApiError(e, failed);
    }
}
