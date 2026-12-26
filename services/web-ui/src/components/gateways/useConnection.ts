import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { connectionForForm, connectionProblems, fieldNamed, newConnection } from '@/lib/gatewayConfig';
import type { Connection, DriverType } from '@/lib/gatewayFields';
import type { Gateway } from '@/types';

/**
 * The protocol and the connection being written, by the gateway form and by the
 * new-plant wizard: each protocol keeps what was written for it, and what is
 * wrong is said by field, once a save was tried.
 */
export function useConnection(editing?: Gateway | null) {
    const { t, i18n } = useTranslation();
    const [driver, setDriver] = useState<DriverType>(editing?.driver_type ?? 'S7');
    const [written, setWritten] = useState<Partial<Record<DriverType, Connection>>>(
        editing ? { [editing.driver_type]: connectionForForm(editing.driver_type, editing.connection_config) } : {},
    );
    const [tried, setTried] = useState(false);
    const [refused, setRefused] = useState<{ key: string | null; text: string } | null>(null);
    const value = written[driver] ?? newConnection(driver);
    const problems = connectionProblems(driver, value);

    const errors: Record<string, string> = {};
    if (tried) {
        for (const [key, p] of Object.entries(problems)) {
            errors[key] = Array.isArray(p)
                ? t('gatewaysPage.problem_range', { min: p[0].toLocaleString(i18n.language), max: p[1].toLocaleString(i18n.language) })
                : t(p === 'required' ? 'gatewaysPage.required' : `gatewaysPage.problem_${p}`);
        }
    }
    if (refused?.key) errors[refused.key] = refused.text;

    return {
        driver,
        value,
        errors,
        problems,
        /** Nothing is wrong, as far as the form can tell. */
        ready: Object.keys(problems).length === 0,
        /** What the server said, when it is about no field in particular. */
        refusal: refused && !refused.key ? refused.text : undefined,
        setDriver: (d: DriverType) => { setDriver(d); setTried(false); setRefused(null); },
        setValue: (c: Connection) => { setWritten((w) => ({ ...w, [driver]: c })); setRefused(null); },
        /** A save is tried: from now on what is wrong is said. */
        check: () => { setTried(true); setRefused(null); },
        /** The server did not take it: said on the field it names, if that is one of those in sight. */
        refuse: (message: string, inSight?: string[]) => {
            const key = fieldNamed(driver, value, message);
            setRefused({ key: key && (!inSight || inSight.includes(key)) ? key : null, text: message.replace(/^backup: /, '') });
        },
    };
}
