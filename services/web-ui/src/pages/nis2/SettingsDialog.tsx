import { useState } from 'react';
import { Link } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { nis2RegistersApi, type Meta, type Settings } from '@/api/nis2Registers';
import { Input } from '@/components/ui/input';
import { Check, Field, RecordDialog } from './common';
import { SELECT, today, useText, useWrite } from './shared';
import { NativeSelect } from '@/components/ui/native-select';

/** What the calendar counts from, the categorisation model, the reminders. */
export function SettingsDialog({ org, manager, meta, settings, onClose }: { org: number; manager: boolean; meta: Meta; settings: Settings; onClose: () => void }) {
    const { t } = useTranslation();
    const tx = useText();
    const [listed, setListed] = useState(settings.listed_on);
    const [model, setModel] = useState(settings.acn_model);
    const [on, setOn] = useState(settings.reminders_on);
    const [days, setDays] = useState(settings.alert_days.join(', '));
    const [overdue, setOverdue] = useState(settings.alert_overdue);
    const save = useWrite(() => nis2RegistersApi.saveSettings(org, {
        listed_on: listed, acn_model: model, alert_overdue: overdue,
        alert_days: days.split(/[\s,;]+/).filter(Boolean).map(Number),
        // Untouched, the reminders keep following the kind of entity.
        ...(on !== settings.reminders_on ? { reminders: on } : {}),
    }), onClose);
    return (
        <RecordDialog title={t('nis2reg.set.title')} description={t('nis2reg.set.help')} manager={manager} pending={save.isPending} onClose={onClose} onSave={() => save.mutate()}>
            <Field label={t('nis2reg.set.listed_on')} help={t('nis2reg.set.listed_help')}>{(i) => <Input id={i} type="date" max={today()} value={listed} onChange={(e) => setListed(e.target.value)} />}</Field>
            <Field label={t('nis2reg.set.model')} help={tx(meta.catalog.models.find((m) => m.key === model)?.description) || t('nis2reg.set.model_help')}>{(i) => (
                <NativeSelect id={i} className={SELECT} value={model} onChange={(e) => setModel(Number(e.target.value))}>
                    <option value={0}>{t('nis2reg.set.model_none')}</option>
                    {meta.catalog.models.map((m) => <option key={m.key} value={m.key}>{tx(m.title)}</option>)}
                </NativeSelect>)}</Field>
            <Check label={t('nis2reg.set.reminders')} checked={on} onChange={setOn} />
            <p className="text-xs text-muted-foreground">{t('nis2reg.set.reminders_help')} {meta.incidents_on && <Link to="/settings/modules/nis2" className="underline">{t('nis2reg.set.contacts_link')}</Link>}</p>
            {on && <>
                <Field label={t('nis2reg.set.days')} help={t('nis2reg.set.days_help')}>{(i) => <Input id={i} value={days} pattern="[0-9,; ]*" onChange={(e) => setDays(e.target.value)} />}</Field>
                <Check label={t('nis2reg.set.overdue')} checked={overdue} onChange={setOverdue} />
            </>}
        </RecordDialog>
    );
}
