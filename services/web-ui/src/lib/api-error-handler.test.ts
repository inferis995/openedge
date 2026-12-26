import { AxiosError, type AxiosResponse } from 'axios';
import { toast } from 'sonner';
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import i18n from '@/i18n';
import { formatApiError, markNotSigned, showApiError } from './api-error-handler';

const refused = (status: number, data: unknown) =>
    new AxiosError('refused', 'ERR_BAD_REQUEST', undefined, undefined, { status, data } as AxiosResponse);

describe('what a refusal says', () => {
    beforeAll(async () => { await i18n.changeLanguage('it'); });
    afterEach(() => vi.restoreAllMocks());

    it('says a known code in the language of the user', () => {
        expect(formatApiError(refused(409, { error: 'the unit of UP1 is running batch B7', code: 'unit_busy' })).message)
            .toBe("L'unità sta già eseguendo un altro batch.");
    });
    it('puts in the sentence what the answer names', () => {
        expect(formatApiError(refused(409, { error: 'x', code: 'accounts_limited_to_it', accounts: ['anna', "d'ora"] })).message).toContain(": anna, d'ora.");
    });
    it("keeps the server's own sentence for a code it does not know, or none", () => {
        expect(formatApiError(refused(409, { error: 'the site still has areas' })).message).toBe('the site still has areas');
        expect(formatApiError(refused(409, { error: 'in use: it has sub-meters', code: 'in_use' })).message).toBe('in use: it has sub-meters');
    });
    it('says nothing when the person closes the signature dialog', () => {
        const error = vi.spyOn(toast, 'error').mockReturnValue(1);
        const e = refused(428, { error: 'this action needs a signature', code: 'signature_required' });
        markNotSigned(e);
        showApiError(e, 'Approvazione non riuscita');
        expect(error).not.toHaveBeenCalled();
        expect(formatApiError(e).message).toBe('Operazione non firmata: non è stata eseguita.');
    });
});
