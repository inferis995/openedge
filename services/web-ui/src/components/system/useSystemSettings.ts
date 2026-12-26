import { useCallback, useEffect, useState } from 'react';
import { toast } from 'sonner';
import { useTranslation } from 'react-i18next';

import { systemApi, type GlobalSettings, type UpdateSettingsRequest } from '@/api/system';
import { showApiError } from '@/lib/api-error-handler';
import { startLoad } from '@/lib/startLoad';

/**
 * The platform's settings for one page of the settings area. Read again when
 * the organization changes and after a save; while that happens the values
 * already on screen stay there.
 */
export function useSystemSettings(orgId: number | null) {
    const [settings, setSettings] = useState<GlobalSettings | null>(null);
    const [loading, setLoading] = useState(true);
    const [error, setError] = useState<unknown>(null);

    const reload = useCallback(async () => {
        try {
            const data = await systemApi.getSettings();
            if (data) setSettings(data);
            setError(null);
        } catch (e) {
            console.error('Failed to load settings:', e);
            setError(e);
        } finally {
            setLoading(false);
        }
    }, []);

    useEffect(() => { startLoad(reload); }, [orgId, reload]);

    return { settings, loading, error, reload };
}

/**
 * The form of one card, holding only the settings of that card. It follows
 * the server's values when those change, so saving one card does not throw
 * away what is being typed in the next one.
 */
export function useCardForm<T extends object>(saved: T) {
    const key = JSON.stringify(saved);
    const [form, setForm] = useState(saved);
    const [seededFrom, setSeededFrom] = useState(key);
    if (seededFrom !== key) {
        setSeededFrom(key);
        setForm(saved);
    }
    const set = (change: Partial<T>) => setForm((f) => ({ ...f, ...change }));
    return { form, set, dirty: JSON.stringify(form) !== key, reset: () => setForm(saved) };
}

/** Saves some of the settings and says how it went. */
export function useSaveSettings(onSaved: () => void | Promise<void>) {
    const { t } = useTranslation();
    const [saving, setSaving] = useState(false);
    const save = async (update: UpdateSettingsRequest, message: string): Promise<boolean> => {
        setSaving(true);
        try {
            await systemApi.updateSettings(update);
            toast.success(message);
            await onSaved();
            return true;
        } catch (e) {
            showApiError(e, t('systemPage.settings_save_failed'));
            return false;
        } finally {
            setSaving(false);
        }
    };
    return { saving, save };
}
