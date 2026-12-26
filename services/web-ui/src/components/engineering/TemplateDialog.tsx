import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { engineeringApi, type Template } from '@/api/engineering';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { DRIVERS } from '@/lib/gatewayDrivers';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Field } from '@/components/ui/field';
import { NativeSelect } from '@/components/ui/native-select';
import { Textarea } from '@/components/ui/textarea';

const MODELS = ['ahu', 'fcu', 'vav', 'chiller', 'boiler', 'pump', 'panel', 'genset', 'fire_zone'];

function parse(text: string): Template | null {
    try {
        const v = JSON.parse(text) as Template;
        return v && typeof v === 'object' ? v : null;
    } catch {
        return null;
    }
}

/** A point template: drafted from a kind of unit or taken from a saved one, corrected as JSON, saved. */
export function TemplateDialog({ open, onClose, chosen, canSave, text, onText, onSaved }: {
    open: boolean; onClose: () => void;
    /** The template chosen in the page, offered as a start. */
    chosen?: Template;
    canSave: boolean;
    /** Kept by the page: closing the dialog does not lose what was written. */
    text: string; onText: (v: string) => void;
    onSaved: (key: string) => void;
}) {
    const { t } = useTranslation();
    const [model, setModel] = useState('ahu');
    const [protocol, setProtocol] = useState('BACNET_IP');
    const [busy, setBusy] = useState(false);
    const parsed = parse(text);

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
    const draft = () => run(async () => onText(JSON.stringify(await engineeringApi.draft(model, protocol), null, 2)));
    const save = () => run(async () => {
        const saved = await engineeringApi.saveTemplate(JSON.parse(text) as Template);
        showApiSuccess(t('engineering.template.saved', { key: saved.key }));
        onSaved(saved.key);
        onClose();
    });

    return (
        <Dialog open={open} onOpenChange={(o) => !o && onClose()}>
            <DialogContent className="max-w-3xl">
                <DialogHeader>
                    <DialogTitle>{t('engineering.template.editor')}</DialogTitle>
                    <DialogDescription>{t('engineering.template.editor_desc')}</DialogDescription>
                </DialogHeader>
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
                        <Button variant="outline" disabled={busy} onClick={() => void draft()}>{t('engineering.template.draft')}</Button>
                    </div>
                    {chosen && (
                        <Button variant="link" className="h-auto p-0" onClick={() => onText(JSON.stringify(chosen, null, 2))}>
                            {t('engineering.template.edit', { name: chosen.name })}
                        </Button>
                    )}
                    <Field label={t('engineering.template.json')} htmlFor="eng-json"
                        error={text.trim() !== '' && !parsed && t('engineering.template.bad_json')}
                        hint={parsed && t('engineering.template.parsed', { name: parsed.name ?? parsed.key ?? '–', count: parsed.points?.length ?? 0 })}>
                        <Textarea id="eng-json" rows={14} value={text} spellCheck={false} onChange={(e) => onText(e.target.value)} className="font-mono text-xs leading-5" />
                    </Field>
                    <p className="text-sm text-muted-foreground">{t('engineering.template.patterns')}</p>
                </div>
                <DialogFooter>
                    {!canSave && <p className="text-sm text-muted-foreground max-sm:order-last sm:mr-auto sm:self-center">{t('engineering.admin_only')}</p>}
                    <Button variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                    <Button disabled={!canSave || !parsed || busy} onClick={() => void save()}>{t('engineering.template.save')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}
