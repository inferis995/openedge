import { useState } from 'react';
import { useMutation, useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { incidentsApi, type Incident, type IncidentInput, type Severity } from '@/api/incidents';
import { SEVERITIES, useLang } from '@/components/incidents/shared';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Field } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { NativeSelect } from '@/components/ui/native-select';
import { Textarea } from '@/components/ui/textarea';
import { showApiError } from '@/lib/api-error-handler';
import { fromLocalInput, toLocalInput } from '@/lib/incidents';

/** The form of a new incident: what is known now; the rest comes later. */
export function NewIncidentDialog({ org, open, onOpenChange, onCreated, manager }: {
    org: number; open: boolean; onOpenChange: (v: boolean) => void; onCreated: (x: Incident) => void; manager: boolean;
}) {
    const { t } = useTranslation();
    const lang = useLang();
    const meta = useQuery({ queryKey: ['nis2', 'meta', org], queryFn: () => incidentsApi.meta(org), enabled: open });
    const nowLocal = toLocalInput(new Date().toISOString());
    const [form, setForm] = useState({ title: '', description: '', severity: 'medium' as Severity, category: '', detected: nowLocal, aware: nowLocal, drill: false });
    const set = <K extends keyof typeof form>(k: K, v: (typeof form)[K]) => setForm((f) => ({ ...f, [k]: v }));
    const create = useMutation({
        mutationFn: () => {
            const body: IncidentInput = { title: form.title.trim(), description: form.description, severity: form.severity, drill: form.drill,
                detected_at: fromLocalInput(form.detected), aware_at: fromLocalInput(form.aware) };
            if (form.category) body.category = form.category;
            return incidentsApi.create(org, body);
        },
        onSuccess: (x) => { onOpenChange(false); onCreated(x); },
        onError: (e) => showApiError(e, t('nis2.create_failed')),
    });
    return (
        <Dialog open={open} onOpenChange={onOpenChange}>
            <DialogContent className="max-w-xl">
                <DialogHeader>
                    <DialogTitle>{t('nis2.new')}</DialogTitle>
                    <DialogDescription>{t(manager ? 'nis2.new_help' : 'nis2.new_help_member')}</DialogDescription>
                </DialogHeader>
                <form id="nis2-new" className="grid gap-4 sm:grid-cols-2" onSubmit={(e) => { e.preventDefault(); if (form.title.trim()) create.mutate(); }}>
                    <Field label={t('nis2.f.title')} htmlFor="nis2-title" className="sm:col-span-2">
                        <Input id="nis2-title" required value={form.title} onChange={(e) => set('title', e.target.value)} placeholder={t('nis2.f.title_placeholder')} />
                    </Field>
                    <Field label={t('nis2.detected_at')} htmlFor="nis2-det">
                        <Input id="nis2-det" type="datetime-local" value={form.detected} onChange={(e) => set('detected', e.target.value)} />
                    </Field>
                    <Field label={t('nis2.aware_at')} htmlFor="nis2-aware" hint={t('nis2.aware_hint')}>
                        <Input id="nis2-aware" type="datetime-local" value={form.aware} onChange={(e) => set('aware', e.target.value)} />
                    </Field>
                    <Field label={t('nis2.severity_label')} htmlFor="nis2-sev">
                        <NativeSelect id="nis2-sev" className="w-full" value={form.severity} onChange={(e) => set('severity', e.target.value as Severity)}>
                            {SEVERITIES.map((s) => <option key={s} value={s}>{t(`nis2.severity.${s}`)}</option>)}
                        </NativeSelect>
                    </Field>
                    <Field label={t('nis2.f.category')} htmlFor="nis2-cat">
                        <NativeSelect id="nis2-cat" className="w-full" value={form.category} onChange={(e) => set('category', e.target.value)}>
                            <option value="">{t('nis2.f.category_unknown')}</option>
                            {(meta.data?.taxonomy.categories ?? []).map((c) => <option key={c.key} value={c.key}>{c.name[lang]}</option>)}
                        </NativeSelect>
                    </Field>
                    <Field label={t('nis2.f.description')} htmlFor="nis2-desc" optional className="sm:col-span-2">
                        <Textarea id="nis2-desc" rows={3} value={form.description} onChange={(e) => set('description', e.target.value)} />
                    </Field>
                    <label className="flex items-start gap-2 text-sm sm:col-span-2">
                        <Checkbox className="mt-0.5" checked={form.drill} onCheckedChange={(v) => set('drill', v === true)} />
                        <span>{t('nis2.drill')}<span className="block text-muted-foreground">{t('nis2.f.drill')}</span></span>
                    </label>
                </form>
                <DialogFooter>
                    <Button variant="outline" onClick={() => onOpenChange(false)}>{t('common.cancel')}</Button>
                    <Button type="submit" form="nis2-new" disabled={!form.title.trim() || create.isPending}>{t('nis2.create')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}
