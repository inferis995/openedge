import { useLocation } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { MapPinned } from 'lucide-react';
import { usePlantScopeStore } from '@/stores/usePlantScopeStore';

/**
 * Says, above a page, that part of it is missing because the account is
 * limited to some sites or areas. Without it an empty list reads as "there is
 * nothing here", and a page of the whole organization as a fault.
 */
const PlantScopeNotice = () => {
    const { t } = useTranslation();
    const { pathname } = useLocation();
    const page = usePlantScopeStore((s) => s.page);
    if (page !== pathname) return null;
    return (
        <p role="status" className="mb-4 flex items-start gap-2 rounded-md border bg-muted/50 px-3 py-2 text-sm text-muted-foreground">
            <MapPinned className="mt-0.5 size-4 shrink-0" aria-hidden />
            {t('plantScope.page')}
        </p>
    );
};

export default PlantScopeNotice;
