import type { TFunction } from 'i18next';
import type { CustomFieldDef, CustomRole, CustomValues, FieldError } from '@/api/customFields';
import { canEdit, checkValue, lockedIn, type ClientError } from '@/lib/customFields';

/** The message of a refused value, in the user's language. */
export function errorText(t: TFunction, d: CustomFieldDef, e: FieldError | ClientError): string {
    const param = e.param ?? '';
    const lengthy = d.type === 'text' || d.type === 'long_text';
    switch (e.code) {
        case 'required': return t('customFields.err.required');
        case 'min': return t(lengthy ? 'customFields.err.min_len' : d.type === 'multi_choice' ? 'customFields.err.min_count' : 'customFields.err.min', { n: param });
        case 'max': return t(lengthy ? 'customFields.err.max_len' : d.type === 'multi_choice' ? 'customFields.err.max_count' : 'customFields.err.max', { n: param });
        case 'regex': return t('customFields.err.regex');
        case 'type': return t(`customFields.err.type_${d.type}`, { defaultValue: t('customFields.err.type') });
        case 'option': return t('customFields.err.option');
        case 'link': return t('customFields.err.link');
        case 'locked': return t('customFields.err.locked');
        case 'read_only': return t('customFields.err.read_only');
        case 'too_long': return t('customFields.err.too_long', { n: param });
    }
    return 'message' in e ? e.message : t('customFields.err.type');
}

/** Checks the values a form is about to send; the errors by key (empty: fine). */
export function checkAll(defs: CustomFieldDef[], values: CustomValues, role: CustomRole, state?: string): Record<string, ClientError> {
    const out: Record<string, ClientError> = {};
    for (const d of defs) {
        if (!canEdit(d, role) || lockedIn(d, state)) continue;
        const e = checkValue(d, values[d.key]);
        if (e) out[d.key] = e;
    }
    return out;
}
