import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';

import { systemApi } from '@/api/system';
import { SettingsCard } from '@/components/settings/SettingsCard';
import { SaveBar, SettingsField } from '@/components/settings/SettingsForm';
import { ConfirmDialog } from '@/components/ui/confirm-dialog';
import { Input } from '@/components/ui/input';

interface Props {
    /** What the server has; undefined while loading, or when it could not be read. */
    current?: string;
    onSaved?: () => void;
}

const MAX_DAYS = 3650;

/** 0 keeps the history for ever, so it is the longest window of all. */
const isShorter = (current: number, next: number) => next > 0 && (current === 0 || next < current);

/**
 * How long the process history is kept: the only place it is set. A shorter
 * window deletes data for good, so it is saved only after a confirmation.
 */
const HistoryRetentionCard = ({ current, onSaved }: Props) => {
    const { t } = useTranslation();
    const saved = current !== undefined && /^\d+$/.test(current) ? Number(current) : undefined;
    const [text, setText] = useState(saved === undefined ? '' : String(saved));
    const [saving, setSaving] = useState(false);
    const [confirming, setConfirming] = useState(false);

    // Follow the server's value; adjusted during render so the old one is never painted.
    const [seededFrom, setSeededFrom] = useState(saved);
    if (seededFrom !== saved) {
        setSeededFrom(saved);
        setText(saved === undefined ? '' : String(saved));
    }

    const days = /^\d+$/.test(text.trim()) ? Number(text) : NaN;
    const valid = Number.isInteger(days) && days <= MAX_DAYS;
    const label = (n: number) => (n === 0 ? t('systemPage.forever') : t('systemPage.days_count', { count: n }));

    const save = async (confirmed: boolean) => {
        setSaving(true);
        try {
            await systemApi.updateSettings({
                historian_retention_days: days,
                ...(confirmed ? { confirm_retention_reduction: true } : {}),
            });
            toast.success(t('systemPage.retention_saved'));
            onSaved?.();
        } catch (error) {
            console.error(error);
            toast.error(t('systemPage.retention_save_failed'));
        } finally {
            setSaving(false);
        }
    };

    const shorter = saved !== undefined && valid && isShorter(saved, days);

    return (
        <SettingsCard title={t('systemPage.hist_retention')} description={t('systemPage.hist_retention_desc')}
            footer={<SaveBar className="w-full" dirty={saved !== undefined && text.trim() !== String(saved)} valid={valid && days !== saved} saving={saving}
                onReset={() => setText(saved === undefined ? '' : String(saved))}
                onSave={() => { if (shorter) setConfirming(true); else void save(false); }} />}>
            <SettingsField id="hist-retention" label={t('systemPage.hist_retention_keep')} help={t('systemPage.hist_retention_hint')} className="py-0">
                <div className="flex items-center gap-2">
                    <Input id="hist-retention" type="number" min={0} max={MAX_DAYS} value={text} disabled={saved === undefined}
                        aria-invalid={saved !== undefined && !valid} onChange={(e) => setText(e.target.value)} className="w-28" />
                    <span className="text-sm text-muted-foreground">{t('systemPage.days')}</span>
                </div>
                {saved !== undefined && !valid && <p role="alert" className="mt-1 text-xs font-medium text-status-critical">{t('systemPage.err_retention')}</p>}
                {shorter && <p role="alert" className="mt-1 text-xs font-medium text-status-warning">{t('systemPage.hist_retention_warn')}</p>}
                {days === 0 && <p className="mt-1 text-xs font-medium text-status-warning">{t('systemPage.hist_retention_forever')}</p>}
            </SettingsField>
            {saved !== undefined && (
                <ConfirmDialog
                    open={confirming}
                    title={t('systemPage.hist_retention_confirm_title', { days: label(days) })}
                    description={t('systemPage.hist_retention_confirm_desc', { current: label(saved), next: label(days) })}
                    confirmLabel={t('systemPage.hist_retention_confirm_action')}
                    destructive
                    onConfirm={() => void save(true)}
                    onCancel={() => setConfirming(false)}
                />
            )}
        </SettingsCard>
    );
};

export default HistoryRetentionCard;
