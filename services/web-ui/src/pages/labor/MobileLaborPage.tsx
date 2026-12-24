import { useTranslation } from 'react-i18next';
import { Timer } from '@/components/icons';
import { PageHeader } from '@/components/ui/page-header';
import { ConnectionBanner } from '@/components/verticals/kit';
import { useQueryHealth } from '@/hooks/useQueryHealth';
import LaborClock from '@/components/labor/LaborClock';

/** My hours on the phone (the PWA): what I am clocked on, stop it, scan
 * the order's or the operation's code (or type it) to clock on it. */
export default function MobileLaborPage() {
    const { t } = useTranslation();
    const health = useQueryHealth(['lab-me']);
    return (
        <div className="mx-auto max-w-lg space-y-3">
            <PageHeader title={t('lab.mobile_title')} icon={Timer} description={t('lab.mobile_help')} />
            <ConnectionBanner errors={health.errors} lastUpdate={health.lastUpdate || undefined} />
            <LaborClock source="mobile" />
        </div>
    );
}
