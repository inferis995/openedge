import { useId } from 'react';
import { useTranslation } from 'react-i18next';
import type { TagStorage } from '@/api/history';
import { Info } from '@/components/icons';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Label } from '@/components/ui/label';
import { Switch } from '@/components/ui/switch';
import { formatNumber } from '@/lib/historyFormat';
import {
    DEFAULT_MAX_INTERVAL_S, estimateSpace, everyOneStored, formatBytes, hasDeadband, hasTrendLine, mostPerDay, storageErrors, storageWords, withMode,
    type StorageValue,
} from '@/lib/storageSettings';
import { DeadbandField, LeastField, LineField, ModeField, MostField } from './fields';

interface Props {
    value: StorageValue;
    onChange: (v: StorageValue) => void;
    tag: Pick<TagStorage, 'data_type' | 'unit'>;
    /** How the tag is stored now and what that has made; undefined for a new one. */
    now?: TagStorage;
    /** Of the installation: its longest interval, and for how many days it keeps the history. */
    defaultMaxS?: number;
    retentionDays?: number;
    disabled?: boolean;
}

/** Whether, when and how the readings of a tag are stored, and what that comes to. */
export function StorageFields({ value, onChange, tag, now, defaultMaxS = DEFAULT_MAX_INTERVAL_S, retentionDays, disabled }: Props) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    const id = useId();
    const set = (c: Partial<StorageValue>) => onChange({ ...value, ...c });
    const errors = storageErrors(value);
    const wrong = value.historize && Object.values(errors).some((e) => e !== 'interval_missing');
    const rare = !!now && everyOneStored(now, value, defaultMaxS);
    const most = mostPerDay(value);
    const space = value.historize && now && retentionDays !== undefined ? estimateSpace(now.readings_24h, retentionDays) : null;
    const count = (n: number) => formatNumber(n, 0, lang);

    return (
        <div className="grid grid-cols-[minmax(0,1fr)] gap-4">
            <div className="flex min-h-9 items-center gap-3">
                <Switch id={id} checked={value.historize} disabled={disabled} onCheckedChange={(historize) => set({ historize })} />
                <Label htmlFor={id}>{t('historyStorage.fields.store')}</Label>
            </div>
            {value.historize && (
                <>
                    <ModeField value={value.mode} onChange={(m) => onChange(withMode(value, m))} disabled={disabled} />
                    <div className="grid gap-4 sm:grid-cols-2">
                        {value.mode === 'change' && hasDeadband(tag) && (
                            <DeadbandField value={value.deadband} onChange={(deadband) => set({ deadband })} unit={tag.unit} error={errors.deadband} disabled={disabled} />
                        )}
                        {(value.mode !== 'all' || value.min_interval_ms > 0) && (
                            <LeastField key={value.mode} value={value.min_interval_ms} onChange={(min_interval_ms) => set({ min_interval_ms })}
                                interval={value.mode === 'interval'} error={errors.min_interval_ms} disabled={disabled} />
                        )}
                        {value.mode === 'change' && (
                            <MostField value={value.max_interval_s} onChange={(max_interval_s) => set({ max_interval_s })} defaultMaxS={defaultMaxS}
                                error={errors.max_interval_s} disabled={disabled} />
                        )}
                        {hasTrendLine(tag) && (
                            <LineField value={value.trend_line} onChange={(trend_line) => set({ trend_line })} disabled={disabled}
                                auto={now && now.trend_line === 'auto' ? now.line : undefined} />
                        )}
                    </div>
                </>
            )}
            <div className="space-y-1 border-l-4 border-border pl-3 text-sm">
                <p aria-live="polite" data-testid="storage-words">{wrong ? t('historyStorage.fields.to_fix') : storageWords(value, tag, defaultMaxS, lang, t)}</p>
                {most !== null && !errors.min_interval_ms && <p className="text-muted-foreground">{t('historyStorage.fields.at_most_a_day', { n: count(most), count: most })}</p>}
                {now && now.historize && (
                    <p className="text-muted-foreground">
                        {t('historyStorage.fields.made', { n: count(now.readings_24h), count: now.readings_24h })}
                        {space && now.readings_24h > 0 && `, ${t(space.forever ? 'historyStorage.fields.space_year' : 'historyStorage.fields.space', { size: formatBytes(space.kept, lang), days: count(space.days) })}`}.
                    </p>
                )}
            </div>
            {rare && (
                <Alert variant="info">
                    <Info aria-hidden />
                    <AlertDescription>{t('historyStorage.fields.rare')}</AlertDescription>
                </Alert>
            )}
        </div>
    );
}
