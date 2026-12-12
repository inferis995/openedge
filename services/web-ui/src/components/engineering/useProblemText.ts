import { useTranslation } from 'react-i18next';

import type { Problem } from '@/api/engineering';

/** One problem in the user's language: the code's sentence, the field, the value. */
export function useProblemText() {
    const { t } = useTranslation();
    return (p: Problem) => {
        const what = t(`engineering.problem.${p.code}`, { defaultValue: p.code });
        const parts = [p.line > 0 ? t('engineering.line', { line: p.line }) : '', p.field ?? '', what, p.value ? `(${p.value})` : ''];
        return parts.filter(Boolean).join(' · ');
    };
}
