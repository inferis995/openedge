import { useLocation } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { MapPin } from '@/components/icons';
import { Alert } from '@/components/ui/alert';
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
        <Alert variant="info" className="mb-4">
            <MapPin aria-hidden />
            <p>{t('plantScope.page')}</p>
        </Alert>
    );
};

export default PlantScopeNotice;
