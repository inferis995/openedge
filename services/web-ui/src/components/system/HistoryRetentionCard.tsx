import { useState } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Link } from 'react-router-dom';
import { toast } from 'sonner';

import { systemApi, type UpdateSettingsRequest } from '@/api/system';
import { SettingsCard } from '@/components/settings/SettingsCard';
import { SaveBar, SettingsField } from '@/components/settings/SettingsForm';
import { MostField } from '@/components/storage/fields';
import { ConfirmDialog } from '@/components/ui/confirm-dialog';
import { Input } from '@/components/ui/input';
import { formatApiError } from '@/lib/api-error-handler';
import { MAX_MAX_INTERVAL_S } from '@/lib/storageSettings';

interface Props {
    /** What the server has; undefined while loading, or when it could not be read. */
    current?: string;
    /** The longest time between two readings of a tag that has none of its own, in seconds. */
    longest?: string;
    onSaved?: () => void;
}

const MAX_DAYS = 3650;

/** 0 keeps the history for ever, so it is the longest window of all. */
const isShorter = (current: number, next: number) => next > 0 && (current === 0 || next < current);

const whole = (s: string | undefined) => (s !== undefined && /^\d+$/.test(s.trim()) ? Number(s) : undefined);

/**
 * What holds for the whole process history: how long it is kept, and how
 * often a value that does not change is stored. The only place they are set.
 * A shorter window deletes data for good, so it is saved only after a
 * confirmation.
 */
const HistoryRetentionCard = ({ current, longest, onSaved }: Props) => {
    const { t } = useTranslation();
    const client = useQueryClient();
    const saved = whole(current), savedMost = whole(longest);
    const [text, setText] = useState(saved === undefined ? '' : String(saved));
    const [most, setMost] = useState(savedMost ?? 0);
    const [saving, setSaving] = useState(false);
    const [confirming, setConfirming] = useState(false);

    // Follow the server's values; adjusted during render so the old ones are never painted.
    const [seededFrom, setSeededFrom] = useState(saved);
    if (seededFrom !== saved) {
        setSeededFrom(saved);
        setText(saved === undefined ? '' : String(saved));
    }
    const [seededMost, setSeededMost] = useState(savedMost);
    if (seededMost !== savedMost) {
        setSeededMost(savedMost);
        setMost(savedMost ?? 0);
    }

    const days = whole(text) ?? NaN;
    const valid = Number.isInteger(days) && days <= MAX_DAYS;
    const mostValid = most >= 0 && most <= MAX_MAX_INTERVAL_S;
    const daysChanged = saved !== undefined && days !== saved;
    const mostChanged = savedMost !== undefined && most !== savedMost;
    const label = (n: number) => (n === 0 ? t('systemPage.forever') : t('systemPage.days_count', { count: n }));

    const save = async (confirmed: boolean) => {
        setSaving(true);
        try {
            const change: UpdateSettingsRequest = {
                ...(daysChanged ? { historian_retention_days: days } : {}),
                ...(confirmed ? { confirm_retention_reduction: true } : {}),
                ...(mostChanged ? { historian_max_interval_s: most } : {}),
            };
            await systemApi.updateSettings(change);
            // A server that does not know the setting answers that all went well.
            if (mostChanged && whole((await systemApi.getSettings()).historian_max_interval_s) !== most) {
                toast.error(t('historyStorage.installation.not_taken'));
            } else {
                toast.success(t('historyStorage.installation.saved'));
            }
            await client.invalidateQueries({ queryKey: ['history-storage'] });
            onSaved?.();
        } catch (error) {
            toast.error(t('historyStorage.installation.not_saved'), { description: formatApiError(error).message });
        } finally {
            setSaving(false);
        }
    };

    const shorter = saved !== undefined && valid && daysChanged && isShorter(saved, days);
    const reset = () => {
        setText(saved === undefined ? '' : String(saved));
        setMost(savedMost ?? 0);
    };

    return (
        <SettingsCard title={t('historyStorage.installation.title')}
            description={<>{t('historyStorage.installation.about')} <Link to="/history-storage" className="text-primary hover:underline">{t('historyStorage.installation.to_tags')}</Link></>}
            footer={<SaveBar className="w-full" dirty={(saved !== undefined && text.trim() !== String(saved)) || mostChanged} saving={saving}
                valid={saved !== undefined && valid && mostValid && (daysChanged || mostChanged)} onReset={reset}
                onSave={() => { if (shorter) setConfirming(true); else void save(false); }} />}>
            <div className="divide-y">
                <SettingsField id="hist-retention" label={t('systemPage.hist_retention_keep')} help={t('systemPage.hist_retention_hint')}>
                    <div className="flex items-center gap-2">
                        <Input id="hist-retention" type="number" min={0} max={MAX_DAYS} value={text} disabled={saved === undefined} aria-describedby="hist-retention-help"
                            aria-invalid={saved !== undefined && !valid} onChange={(e) => setText(e.target.value)} className="w-28" />
                        <span className="text-sm text-muted-foreground">{t('historyStorage.installation.days')}</span>
                    </div>
                    {saved !== undefined && !valid && <p role="alert" className="mt-1 text-xs font-medium text-status-critical">{t('historyStorage.installation.days_range', { max: MAX_DAYS })}</p>}
                    {shorter && <p role="alert" className="mt-1 text-xs font-medium text-status-warning">{t('systemPage.hist_retention_warn')}</p>}
                    {days === 0 && <p className="mt-1 text-xs font-medium text-status-warning">{t('systemPage.hist_retention_forever')}</p>}
                </SettingsField>
                <SettingsField label={t('historyStorage.installation.most')}>
                    {savedMost === undefined ? <p className="min-h-27 text-sm text-muted-foreground">–</p> : (
                        <div className="max-w-sm">
                            <MostField bare value={most} onChange={(v) => setMost(v ?? 0)} defaultMaxS={null} error={mostValid ? undefined : 'max_range'} />
                        </div>
                    )}
                </SettingsField>
            </div>
            {saved !== undefined && (
                <ConfirmDialog
                    open={confirming}
                    title={t('systemPage.hist_retention_confirm_title', { days: label(days) })}
                    description={saved === 0 ? t('systemPage.hist_retention_confirm_desc_forever', { next: label(days) })
                        : t('systemPage.hist_retention_confirm_desc', { current: label(saved), next: label(days) })}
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
