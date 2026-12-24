import { useState } from 'react';
import { AlertTriangle, CheckCircle, Settings2 } from '@/components/icons';
import { Trans, useTranslation } from 'react-i18next';
import { toast } from 'sonner';

import { systemApi } from '@/api/system';
import { Button } from '@/components/ui/button';
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card';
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

    return (
        <Card className="border-border shadow-xs bg-card">
            <CardHeader className="pb-4 border-b border-border">
                <div className="flex items-center gap-3">
                    <div className="w-9 h-9 rounded-lg bg-status-warning/10 border border-status-warning/20 flex items-center justify-center shrink-0">
                        <Settings2 className="h-4 w-4 text-status-warning" />
                    </div>
                    <div>
                        <CardTitle className="text-base text-foreground">{t('systemPage.hist_retention')}</CardTitle>
                        <CardDescription className="text-xs mt-0.5">{t('systemPage.hist_retention_desc')}</CardDescription>
                    </div>
                </div>
            </CardHeader>
            <CardContent className="pt-5 space-y-4">
                <div className="flex gap-3 items-center">
                    <Input
                        type="number"
                        min={0}
                        max={MAX_DAYS}
                        value={text}
                        disabled={saved === undefined}
                        aria-label={t('systemPage.hist_retention')}
                        aria-invalid={saved !== undefined && !valid}
                        onChange={(e) => setText(e.target.value)}
                        className="w-40 font-mono text-sm"
                    />
                    <span className="text-sm text-muted-foreground">{t('systemPage.days')}</span>
                    <Button
                        onClick={() => {
                            if (saved !== undefined && isShorter(saved, days)) setConfirming(true);
                            else void save(false);
                        }}
                        disabled={saving || saved === undefined || !valid || days === saved}
                        size="sm"
                        className="gap-2"
                    >
                        <CheckCircle className="h-3.5 w-3.5" />
                        {saving ? t('systemPage.saving') : t('common.save')}
                    </Button>
                </div>
                <p className="text-xs text-muted-foreground">
                    <Trans i18nKey="systemPage.hist_retention_hint" components={{ code: <code /> }} />
                </p>
                <p className="text-xs text-destructive flex items-center gap-1.5">
                    <AlertTriangle className="h-3 w-3 shrink-0" />
                    {t('systemPage.hist_retention_warn')}
                </p>
            </CardContent>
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
        </Card>
    );
};

export default HistoryRetentionCard;
