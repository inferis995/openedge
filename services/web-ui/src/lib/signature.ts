import { create } from 'zustand';

// Electronic signatures (Compliance pack, docs/modules/COMPLIANCE.md).
//
// An action the organization wants signed answers 428 with code
// "signature_required" and what the dialog needs. The API client
// (api/client.ts) then asks here for a signature — the SignatureDialog,
// mounted once in the layout, draws the request — and sends the same
// request again with {signature: {...}} in its body. A refused signature
// (wrong password or code, two-person rule…) re-opens the dialog with the
// reason; cancelling fails the original request. No page handles any of it.

/** What the server says about the signature it needs (the 428 body). */
export interface SignatureRequirement {
    action: string;
    action_name?: { it: string; en: string };
    record_type?: string;
    record_id?: string;
    record_hash?: string;
    meanings: string[];
    two_person?: boolean;
    mfa: boolean;
    interactive?: boolean;
}

/** What the signer enters: their password (and MFA code), the meaning, a reason. */
export interface SignatureInput {
    password: string;
    totp: string;
    meaning: string;
    reason: string;
}

interface SignatureState {
    request: (SignatureRequirement & { id: number; error?: string; resolve: (s: SignatureInput | null) => void }) | null;
    ask: (r: SignatureRequirement, error?: string) => Promise<SignatureInput | null>;
    settle: (s: SignatureInput | null) => void;
}

let nextId = 0;

export const useSignatureStore = create<SignatureState>((set, get) => ({
    request: null,
    ask: (r, error) =>
        new Promise<SignatureInput | null>((resolve) => {
            get().request?.resolve(null);
            nextId += 1;
            set({ request: { ...r, id: nextId, error, resolve } });
        }),
    settle: (s) => {
        const r = get().request;
        set({ request: null });
        r?.resolve(s);
    },
}));

/** Codes of a refused signature: the dialog is shown again with the reason. */
export const RETRY_CODES = new Set([
    'signature_reauth_failed',
    'signature_mfa_required',
    'signature_meaning',
]);

/** Asks the person for a signature; null when they cancel. */
export function requestSignature(r: SignatureRequirement, error?: string): Promise<SignatureInput | null> {
    return useSignatureStore.getState().ask(r, error);
}

/** The request body with the signature added. */
export function withSignature(data: unknown, s: SignatureInput): string {
    let body: Record<string, unknown> = {};
    if (typeof data === 'string' && data !== '') {
        try {
            body = JSON.parse(data) as Record<string, unknown>;
        } catch {
            body = {};
        }
    } else if (data && typeof data === 'object') {
        body = { ...(data as Record<string, unknown>) };
    }
    body.signature = s;
    return JSON.stringify(body);
}
