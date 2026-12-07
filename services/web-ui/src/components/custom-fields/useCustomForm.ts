import { useCallback, useMemo, useState } from 'react';
import type { CustomEntity, CustomValues, FieldError } from '@/api/customFields';
import { fieldErrors } from '@/api/customFields';
import { useCustomFields } from '@/hooks/useCustomFields';
import { canEdit, changedValues, defaultsOf, isEmpty, type ClientError } from '@/lib/customFields';
import { checkAll } from './formUtils';

/**
 * The custom fields of a create or edit dialog: the values being edited,
 * the errors (the form's own and the server's), what to send. Every dialog
 * of a record that carries custom fields uses it with CustomFieldsForm:
 *
 *   const cf = useCustomForm('lot');
 *   cf.reset(lot?.custom)            // when the dialog opens (none: a new record, with the defaults)
 *   <CustomFieldsForm {...cf.formProps} />
 *   if (!cf.validate()) return;      // before sending
 *   body.custom = cf.payload()       // what changed (a new record: every value)
 *   onError: (e) => cf.serverErrors(e)
 */
export function useCustomForm(entity: CustomEntity, opts: { state?: string; enabled?: boolean; initial?: CustomValues | null } = {}) {
    const { defs, role, lang, isLoading } = useCustomFields(entity, opts.enabled ?? true);
    // initial: the record's values when the dialog opens (none: a new record).
    const [before, setBefore] = useState<CustomValues | null>(() => (opts.initial ? { ...opts.initial } : null));
    const [values, setValues] = useState<CustomValues>(() => (opts.initial ? { ...opts.initial } : {}));
    const [errors, setErrors] = useState<Record<string, FieldError | ClientError>>({});
    const creating = before === null;

    const reset = useCallback((current?: CustomValues | null) => {
        setBefore(current ? { ...current } : null);
        setValues(current ? { ...current } : {});
        setErrors({});
    }, []);

    // A new record starts with the defaults (once the fields are known).
    const shown = useMemo(() => (creating ? { ...defaultsOf(defs), ...values } : values), [creating, defs, values]);

    const onChange = useCallback((key: string, v: unknown) => {
        setValues((prev) => ({ ...prev, [key]: v }));
        setErrors((prev) => {
            if (!prev[key]) return prev;
            const next = { ...prev };
            delete next[key];
            return next;
        });
    }, []);

    const validate = useCallback(() => {
        const e = checkAll(defs, shown, role, opts.state);
        setErrors(e);
        return Object.keys(e).length === 0;
    }, [defs, shown, role, opts.state]);

    /** What to send: a new record's values, or an existing one's changes; undefined when nothing. */
    const payload = useCallback((): CustomValues | undefined => {
        if (creating) {
            const out: CustomValues = {};
            for (const d of defs) {
                if (canEdit(d, role) && !isEmpty(shown[d.key])) out[d.key] = shown[d.key];
            }
            return Object.keys(out).length ? out : undefined;
        }
        const out = changedValues(defs, role, before ?? {}, shown);
        return Object.keys(out).length ? out : undefined;
    }, [creating, defs, role, before, shown]);

    /** Takes the field errors out of a refused write; true when there were some. */
    const serverErrors = useCallback((err: unknown) => {
        const e = fieldErrors(err);
        if (Object.keys(e).length) {
            setErrors(e);
            return true;
        }
        return false;
    }, []);

    return {
        defs, role, lang, isLoading, values: shown, errors, reset, validate, payload, serverErrors,
        has: defs.length > 0,
        formProps: { defs, values: shown, onChange, errors, role, lang, state: opts.state },
    };
}
