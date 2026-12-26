import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { engineeringApi, refusedFor, type Problem, type Template, type TemplatePoint } from '@/api/engineering';
import { formatApiError, showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import { DRIVERS } from '@/lib/gatewayDrivers';
import { AlertCircle, ChevronRight, Plus } from '@/components/icons';
import { Fold } from '@/components/gateways/formParts';
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Field, FormError } from '@/components/ui/field';
import { Segmented } from '@/components/ui/filters';
import { Input } from '@/components/ui/input';
import { NativeSelect } from '@/components/ui/native-select';
import { StatusBadge } from '@/components/ui/status-badge';
import { Textarea } from '@/components/ui/textarea';
import { parseTemplate, pointProblems, saved } from './templatePoint';
import { TemplatePointForm } from './TemplatePointForm';
import { useProblemText } from './useProblemText';
import { WordsInput } from './WordsInput';

const MODELS = ['ahu', 'fcu', 'vav', 'chiller', 'boiler', 'pump', 'panel', 'genset', 'fire_zone'];

/**
 * A point template: drafted from a kind of unit or taken from a saved one,
 * corrected point by point (or as JSON), saved. What was written stays while
 * the page is open.
 */
export function TemplateDialog({ open, onClose, templates, chosen, canSave, onSaved, onDeleted }: {
    open: boolean; onClose: () => void;
    /** Those already saved. */
    templates: Template[];
    /** The template chosen in the page, offered as a start. */
    chosen?: Template;
    canSave: boolean;
    onSaved: (key: string) => void;
    onDeleted: () => void;
}) {
    const { t } = useTranslation();
    const problemText = useProblemText();
    const [draft, setDraft] = useState<Template | null>(null);
    /** The key the draft is saved under; empty for one that is not saved yet. */
    const [opened, setOpened] = useState('');
    const [index, setIndex] = useState<number | null>(null);
    /** The template as text, while it is edited so. */
    const [text, setText] = useState<string | null>(null);
    const [model, setModel] = useState('ahu');
    const [protocol, setProtocol] = useState('BACNET_IP');
    const [busy, setBusy] = useState(false);
    const [tried, setTried] = useState(false);
    const [refused, setRefused] = useState<Problem[]>([]);
    const [error, setError] = useState('');

    const badText = text !== null && text.trim() !== '' && !parseTemplate(text);
    const points = draft?.points ?? [];
    const wrong = points.map((p) => pointProblems(p, points, draft?.protocol));
    const wrongCount = wrong.filter(Boolean).length;
    const nameless = tried && !draft?.name.trim();
    const keyless = tried && !draft?.key.trim();

    const put = (next: Template | null) => {
        setDraft(next);
        setRefused([]);
        setError('');
    };
    const patch = (p: Partial<Template>) => draft && put({ ...draft, ...p });
    const setPoint = (i: number, p: TemplatePoint) => patch({ points: points.map((o, k) => (k === i ? p : o)) });
    const start = (tp: Template | null, key = '') => { put(tp); setOpened(key); setTried(false); setText(null); };

    const run = async (work: () => Promise<void>) => {
        setBusy(true);
        try {
            await work();
        } catch (e) {
            showApiError(e);
        } finally {
            setBusy(false);
        }
    };
    const save = async () => {
        if (!draft) return;
        setTried(true);
        // What is wrong is marked in the form.
        if (wrongCount > 0 || !draft.name.trim() || !draft.key.trim()) return setText(null);
        // As the server keeps it.
        const wanted = draft.key.trim().toLowerCase();
        const other = wanted !== opened && templates.find((tp) => tp.key === wanted);
        if (other && !(await confirmAction({
            title: t('engineering.template.replace_title', { name: other.name }), description: t('engineering.template.replace_text', { key: wanted }), confirmLabel: t('engineering.template.replace'), destructive: true,
        }))) return;
        setBusy(true);
        try {
            const { key } = await engineeringApi.saveTemplate(saved(draft));
            showApiSuccess(t('engineering.template.saved', { key }));
            start(draft, key);
            onSaved(key);
            onClose();
        } catch (e) {
            const problems = refusedFor(e);
            setRefused(problems);
            setError(problems.length ? '' : formatApiError(e).message);
        } finally {
            setBusy(false);
        }
    };
    const startOver = async () => {
        if (await confirmAction({ title: t('engineering.template.restart_title'), description: t('engineering.template.restart_text'), confirmLabel: t('engineering.template.restart'), destructive: true })) start(null);
    };
    const remove = async () => {
        const name = templates.find((tp) => tp.key === opened)?.name ?? draft?.name;
        if (!(await confirmAction({ title: t('engineering.template.delete_title', { name }), description: t('engineering.template.delete_text'), confirmLabel: t('common.delete'), destructive: true }))) return;
        await run(async () => {
            await engineeringApi.deleteTemplate(opened);
            start(null);
            onDeleted();
            onClose();
        });
    };

    const point = index === null ? undefined : points[index];
    if (point && index !== null) {
        return (
            <Dialog open={open} onOpenChange={(o) => !o && onClose()}>
                <DialogContent key={index} className="max-w-2xl content-start">
                    <DialogHeader>
                        <DialogTitle>{t('engineering.template.point_title', { role: point.role || index + 1 })}</DialogTitle>
                        <DialogDescription>{draft?.name}</DialogDescription>
                    </DialogHeader>
                    <TemplatePointForm point={point} protocol={draft?.protocol ?? ''} problems={tried ? wrong[index] : null} onChange={(p) => setPoint(index, p)} />
                    <DialogFooter>
                        <Button variant="outline" className="sm:mr-auto" onClick={() => { patch({ points: points.filter((_, k) => k !== index) }); setIndex(null); }}>{t('engineering.template.point_remove')}</Button>
                        <Button onClick={() => setIndex(null)}>{t('engineering.template.point_done')}</Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>
        );
    }

    return (
        <Dialog open={open} onOpenChange={(o) => !o && onClose()}>
            <DialogContent className="max-w-3xl content-start">
                <DialogHeader>
                    <DialogTitle>{t('engineering.template.editor')}</DialogTitle>
                    <DialogDescription>{t('engineering.template.editor_desc')}</DialogDescription>
                </DialogHeader>
                {!draft && text === null ? (
                    <div className="space-y-4">
                        <div className="grid items-end gap-3 sm:grid-cols-[minmax(0,1fr)_12rem_auto]">
                            <Field label={t('engineering.template.model')} htmlFor="eng-model">
                                <NativeSelect id="eng-model" className="w-full" value={model} onChange={(e) => setModel(e.target.value)}>
                                    {MODELS.map((m) => <option key={m} value={m}>{t(`engineering.model.${m}`)}</option>)}
                                </NativeSelect>
                            </Field>
                            <Field label={t('engineering.template.protocol')} htmlFor="eng-protocol">
                                <NativeSelect id="eng-protocol" className="w-full" value={protocol} onChange={(e) => setProtocol(e.target.value)}>
                                    {DRIVERS.map((d) => <option key={d.type} value={d.type}>{d.label}</option>)}
                                </NativeSelect>
                            </Field>
                            <Button disabled={busy} onClick={() => void run(async () => start(await engineeringApi.draft(model, protocol)))}>{t('engineering.template.draft')}</Button>
                        </div>
                        <div className="flex flex-wrap gap-2 border-t pt-4">
                            {chosen && <Button variant="outline" onClick={() => start(chosen, chosen.key)}>{t('engineering.template.edit', { name: chosen.name })}</Button>}
                            <Button variant="outline" onClick={() => setText('')}>{t('engineering.template.paste')}</Button>
                        </div>
                    </div>
                ) : (
                    <div className="space-y-4">
                        <div className="flex flex-wrap items-center justify-between gap-3">
                            <Segmented value={text === null ? 'form' : 'json'} label={t('engineering.template.view')}
                                onValueChange={(v) => { if (!badText) setText(v === 'json' ? JSON.stringify(draft, null, 2) : null); }}
                                options={[{ value: 'form', label: t('engineering.template.as_form') }, { value: 'json', label: 'JSON' }]} />
                            <Button variant="link" className="h-auto p-0" onClick={() => void startOver()}>{t('engineering.template.restart')}</Button>
                        </div>
                        {text !== null ? (
                            <Field label={t('engineering.template.json')} htmlFor="eng-json" error={badText && t('engineering.template.bad_json')}
                                hint={draft && t('engineering.template.parsed', { name: draft.name || draft.key || '–', count: points.length })}>
                                <Textarea id="eng-json" rows={16} value={text} spellCheck={false} className="font-mono text-xs leading-5"
                                    onChange={(e) => { setText(e.target.value); const next = parseTemplate(e.target.value); if (next) put(next); }} />
                            </Field>
                        ) : draft && (
                            <>
                                <div className="grid gap-4 sm:grid-cols-2">
                                    <Field label={t('engineering.field.name')} htmlFor="tpl-name" error={nameless && t('tags.problem.required')}>
                                        <Input id="tpl-name" value={draft.name} maxLength={120} autoComplete="off" aria-invalid={nameless} onChange={(e) => patch({ name: e.target.value })} />
                                    </Field>
                                    <Field label={t('engineering.field.key')} htmlFor="tpl-key" hint={t('engineering.template.key_hint')} error={keyless && t('tags.problem.required')}>
                                        <Input id="tpl-key" value={draft.key} maxLength={64} className="font-mono" autoComplete="off" spellCheck={false} aria-invalid={keyless} onChange={(e) => patch({ key: e.target.value })} />
                                    </Field>
                                    <Field label={t('engineering.template.model')} htmlFor="tpl-equipment">
                                        <NativeSelect id="tpl-equipment" className="w-full" value={draft.equipment} onChange={(e) => patch({ equipment: e.target.value })}>
                                            {[...new Set([...MODELS, draft.equipment])].filter(Boolean).map((m) => <option key={m} value={m}>{t(`engineering.model.${m}`, { defaultValue: m })}</option>)}
                                        </NativeSelect>
                                    </Field>
                                    <Field label={t('engineering.template.protocol')} htmlFor="tpl-protocol">
                                        <NativeSelect id="tpl-protocol" className="w-full" value={draft.protocol ?? ''} onChange={(e) => patch({ protocol: e.target.value || undefined })}>
                                            <option value="">{t('engineering.template.any_protocol')}</option>
                                            {DRIVERS.map((d) => <option key={d.type} value={d.type}>{d.label}</option>)}
                                        </NativeSelect>
                                    </Field>
                                </div>
                                <section className="space-y-2">
                                    <h3 className="text-sm font-semibold">{t('engineering.template.points', { count: points.length })}</h3>
                                    <div className="overflow-hidden rounded-md border">
                                        <ul className="max-h-80 divide-y overflow-y-auto">
                                            {points.map((p, i) => (
                                                <li key={i}>
                                                    <button type="button" onClick={() => setIndex(i)}
                                                        className="flex w-full items-center gap-3 px-3 py-2 text-left text-sm hover:bg-accent focus-visible:-outline-offset-2 max-sm:min-h-12">
                                                        <span className="grid min-w-0 flex-1 gap-x-3 sm:grid-cols-2">
                                                            <span className="truncate font-medium">{p.name || '–'}</span>
                                                            <span className="truncate font-mono text-xs leading-5 text-muted-foreground">{p.address || '–'}</span>
                                                        </span>
                                                        {tried && wrong[i]
                                                            ? <StatusBadge tone="critical">{t('engineering.template.point_wrong')}</StatusBadge>
                                                            : <span className="w-24 shrink-0 truncate text-right text-xs text-muted-foreground">{[p.data_type, p.unit].filter(Boolean).join(', ')}</span>}
                                                        <ChevronRight size={16} aria-hidden className="shrink-0 text-muted-foreground" />
                                                    </button>
                                                </li>
                                            ))}
                                        </ul>
                                        <div className="border-t p-2 first:border-t-0">
                                            <Button variant="outline" size="sm" onClick={() => { patch({ points: [...points, { role: '', name: '{name}_', address: '', data_type: 'REAL' }] }); setIndex(points.length); }}>
                                                <Plus size={16} aria-hidden /> {t('engineering.template.point_add')}
                                            </Button>
                                        </div>
                                    </div>
                                </section>
                                <div className="border-b">
                                    <Fold title={t('engineering.template.more')} summary={t('engineering.template.more_summary')}>
                                        <div className="grid gap-4 sm:grid-cols-2">
                                            <Field label={t('engineering.field.machine_name')} htmlFor="tpl-machine" hint={t('engineering.template.machine_hint')}>
                                                <Input id="tpl-machine" value={draft.machine_name ?? ''} placeholder="{name}" className="font-mono" autoComplete="off" spellCheck={false} onChange={(e) => patch({ machine_name: e.target.value })} />
                                            </Field>
                                            <Field label={t('engineering.field.line')} htmlFor="tpl-line" optional hint={t('engineering.template.line_hint')}>
                                                <Input id="tpl-line" value={draft.line ?? ''} className="font-mono" autoComplete="off" spellCheck={false} onChange={(e) => patch({ line: e.target.value || undefined })} />
                                            </Field>
                                            <Field label={t('engineering.field.haystack')} htmlFor="tpl-haystack" optional hint={t('engineering.template.haystack_hint')} className="sm:col-span-2">
                                                <WordsInput id="tpl-haystack" words={draft.haystack} onWordsChange={(haystack) => patch({ haystack })} />
                                            </Field>
                                        </div>
                                        {opened && canSave && <Button variant="outline" size="sm" disabled={busy} onClick={() => void remove()}>{t('engineering.template.delete')}</Button>}
                                    </Fold>
                                </div>
                            </>
                        )}
                        <FormError>{tried && wrongCount > 0 ? t('engineering.template.points_wrong', { count: wrongCount }) : (nameless || keyless) && t('gatewaysPage.form_incomplete')}</FormError>
                        <FormError>{error}</FormError>
                        {refused.length > 0 && (
                            <Alert variant="destructive">
                                <AlertCircle aria-hidden />
                                <AlertTitle>{t('engineering.problems', { count: refused.length })}</AlertTitle>
                                <AlertDescription><ul className="space-y-0.5">{refused.map((p, i) => <li key={i}>{problemText(p)}</li>)}</ul></AlertDescription>
                            </Alert>
                        )}
                    </div>
                )}
                <DialogFooter>
                    {!canSave && <p className="text-sm text-muted-foreground max-sm:order-last sm:mr-auto sm:self-center">{t('engineering.template.admin_only')}</p>}
                    <Button variant="outline" onClick={onClose}>{t('common.close')}</Button>
                    {draft && <Button disabled={!canSave || badText || busy} onClick={() => void save()}>{t('engineering.template.save')}</Button>}
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}
