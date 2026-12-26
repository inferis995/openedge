import { useTranslation } from 'react-i18next';

import type { Problem } from '@/api/engineering';
import { refusalText } from '@/components/tags/tagFields';

/** One problem in the user's language: the line, the field, what is wrong with it. */
export function useProblemText() {
    const { t, i18n } = useTranslation();
    return (p: Problem) => {
        const [, point, inside] = /^points\[(\d+)\]\.(.+)$/.exec(p.field ?? '') ?? [];
        const name = inside ?? p.field ?? '';
        const where = [
            p.line > 0 && t('engineering.line', { line: p.line }),
            point && t('engineering.point_n', { n: Number(point) + 1 }),
            name && t([`engineering.field.${name}`, `tags.fields.${name}`], { defaultValue: name }),
        ].filter(Boolean).join(', ');
        const text = i18n.exists(`engineering.problem.${p.code}`)
            ? [where, t(`engineering.problem.${p.code}`, { value: p.value, max: p.max ?? p.value })].filter(Boolean).join(': ')
            : refusalText(t, { ...p, field: name }, where);
        return text.charAt(0).toUpperCase() + text.slice(1);
    };
}
