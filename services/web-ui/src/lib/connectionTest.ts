import type { TFunction } from 'i18next';

/**
 * What the server says after trying a gateway's address, in the user's
 * language. It answers a sentence in English and no code, so the sentences it
 * has are recognised here; one that is not known is shown as it came.
 */
export function connectionTestText(message: string, t: TFunction): string {
    if (message.includes('(outbound policy)')) return t('setup.test_blocked');
    const refused = /^(?:OPC UA c|C)onnection failed to (\S+)$/.exec(message);
    if (refused) return t('setup.test_no_answer', { address: refused[1] });
    const reached = /^Successfully connected to (?:OPC UA server at )?(\S+)$/.exec(message);
    if (reached) return t('setup.test_answer', { address: reached[1] });
    const serial = /^Modbus RTU on (.+?)\. A serial port/.exec(message);
    if (serial) return t('setup.test_serial', { device: serial[1] });
    return message;
}
