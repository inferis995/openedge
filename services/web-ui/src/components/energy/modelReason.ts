import { useTranslation } from 'react-i18next';

/** Why a model was not accepted, in the interface's language: the API says it in English. */
export function useModelReason() {
    const { t, i18n } = useTranslation();
    const n = (s: string) => Number(s).toLocaleString(i18n.language);
    return (reason?: string): string => {
        if (!reason) return '';
        const days = reason.match(/^not enough days.*\((\d+) days/);
        if (days) return t('energy.reason.days', { n: days[1] });
        const r2 = reason.match(/^R² ([\d.]+) below ([\d.]+)/);
        if (r2) return t('energy.reason.r2', { value: n(r2[1]), min: n(r2[2]) });
        const cv = reason.match(/^CV\(RMSE\) ([\d.]+) % above ([\d.]+) %/);
        if (cv) return t('energy.reason.cv', { value: n(cv[1]), max: n(cv[2]) });
        if (/is constant or a combination/.test(reason)) return t('energy.reason.constant');
        return reason;
    };
}
