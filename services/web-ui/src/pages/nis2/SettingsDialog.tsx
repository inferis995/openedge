import { useState } from 'react';
import { Link } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { nis2RegistersApi, type Meta, type Settings } from '@/api/nis2Registers';
import { Input } from '@/components/ui/input';
import { NativeSelect } from '@/components/ui/native-select';
import { Check, Field, FieldGroup, RecordDialog } from './common';
import { today, useText, useWrite } from './shared';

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
        <RecordDialog title={t('nis2reg.set.dialog_title')} description={t('nis2reg.set.help')} manager={manager} pending={save.isPending} onClose={onClose} onSave={() => save.mutate()}>
            <FieldGroup title={t('nis2reg.set.terms')}>
                <Field wide label={t('nis2reg.set.listed_on')} help={t('nis2reg.set.listed_help')}>{(i) => <Input id={i} type="date" className="sm:w-48" max={today()} value={listed} onChange={(e) => setListed(e.target.value)} />}</Field>
                <Field wide label={t('nis2reg.set.model')} help={tx(meta.catalog.models.find((m) => m.key === model)?.description) || t('nis2reg.set.model_help')}>{(i) => (
                    <NativeSelect id={i} className="w-full" value={model} onChange={(e) => setModel(Number(e.target.value))}>
                        <option value={0}>{t('nis2reg.set.model_none')}</option>
                        {meta.catalog.models.map((m) => <option key={m.key} value={m.key}>{tx(m.title)}</option>)}
                    </NativeSelect>)}</Field>
            </FieldGroup>
            <FieldGroup title={t('nis2reg.set.alerts')} help={<>{t('nis2reg.set.reminders_help')} {meta.incidents_on && <Link to="/settings/modules/nis2" className="underline underline-offset-2">{t('nis2reg.set.contacts_link')}</Link>}</>}>
                <Check className="sm:col-span-2" label={t('nis2reg.set.reminders')} checked={on} onChange={setOn} />
                {on && <>
                    <Field wide label={t('nis2reg.set.days')} help={t('nis2reg.set.days_help')}>{(i) => <Input id={i} className="sm:w-48" value={days} pattern="[0-9,; ]*" onChange={(e) => setDays(e.target.value)} />}</Field>
                    <Check className="sm:col-span-2" label={t('nis2reg.set.overdue')} checked={overdue} onChange={setOverdue} />
                </>}
            </FieldGroup>
        </RecordDialog>
    );
}
