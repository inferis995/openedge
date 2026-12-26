import { useTranslation } from 'react-i18next';

import type { Problem } from '@/api/engineering';

/** One problem in the user's language: the line, the field, the code's sentence, the value. */
export function useProblemText() {
    const { t } = useTranslation();
    return (p: Problem) => {
        const what = t(`engineering.problem.${p.code}`, { defaultValue: p.code });
        const where = [p.line > 0 ? t('engineering.line', { line: p.line }) : '', p.field ?? ''].filter(Boolean).join(', ');
        const text = `${where ? `${where}: ` : ''}${what}${p.value ? ` (${p.value})` : ''}`;
        return text.charAt(0).toUpperCase() + text.slice(1);
    };
}
