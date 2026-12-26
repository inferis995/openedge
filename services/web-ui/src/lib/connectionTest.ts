import type { TFunction } from 'i18next';

/** What the server found trying a gateway's connection: a code this page has a sentence for, and its own message. */
export interface ConnectionTest {
    success: boolean;
    message: string;
    code?: string;
    address?: string;
}

/** In the user's language: for a code that is not known, and a connection not configured well, what the server says. */
export function connectionTestText({ code, message, address }: ConnectionTest, t: TFunction): string {
    return code ? t(`setup.test_code.${code}`, { address, defaultValue: message, message: message.replace(/^OPC UA connection failed: /, '') }) : message;
}
