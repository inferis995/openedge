import { Link } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { ChevronRight, Timer } from '@/components/icons';
import { useOrgModules } from '@/hooks/useOrgModules';
import { useNavigationStore } from '@/stores/useNavigationStore';

/** The app's home: my hours (module labor), when the module is on. */
export default function MyHoursLink() {
    const { t } = useTranslation();
    const orgId = useNavigationStore((s) => s.selectedOrgId);
    const mods = useOrgModules(orgId);
    if (mods && !mods.has('labor')) return null;
    return (
        <Link to="/m/labor" className="flex min-h-14 items-center gap-3 rounded-lg border bg-card px-3 py-2 hover:bg-muted/40">
            <Timer className="size-5 text-muted-foreground" aria-hidden />
            <span className="flex-1 text-sm font-medium">{t('lab.mobile_title')}</span>
            <ChevronRight className="size-4 text-muted-foreground" aria-hidden />
        </Link>
    );
}
