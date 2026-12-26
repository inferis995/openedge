import { useTranslation } from 'react-i18next';
import type { Characteristic } from '@/api/mes';
import { fmtNum } from '@/lib/mesFormat';

/** The specification of a measure in words: from, to, or both, with its unit. */
export function Tolerance({ c }: { c: Characteristic }) {
    const { t } = useTranslation();
    const lsl = fmtNum(c.lsl, 6);
    const usl = fmtNum(c.usl, 6);
    const key = c.lsl != null && c.usl != null ? 'tolerance' : c.lsl != null ? 'tolerance_min' : c.usl != null ? 'tolerance_max' : 'tolerance_none';
    return <>{t(`vx.spc.${key}`, { lsl, usl, unit: c.unit })}</>;
}
