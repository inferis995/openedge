import type { RefObject } from 'react';
import { useTranslation } from 'react-i18next';
import { Link } from 'react-router-dom';
import { Fold, ToggleRow } from '@/components/gateways/formParts';
import { Info } from '@/components/icons';
import { TagFormStorage } from '@/components/storage/TagFormStorage';
import { Alert } from '@/components/ui/alert';
import { Field } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { isCalculated } from '@/lib/gatewayDrivers';
import { storageReady } from '@/lib/storageSettings';
import type { Gateway, TagFields } from '@/types';
import { isReadOnlyAddress, takesScanRate } from '../addresses';
import { concerns, fieldName, isNumeric, problemText, tagField, TAG_FIELDS, type FieldName, type Problems, type TagField } from '../tagFields';
import { AddressExamples } from './AddressExamples';
import { ConversionFields } from './ConversionFields';
import { TagFieldInput } from './TagFieldInput';
import { conversionSummary, displaySummary, historySummary, readingSummary, writingSummary } from './tagSummary';

/** The drivers that write only where the gateway says so. */
const ASKS_THE_GATEWAY = new Set(['BACNET_IP', 'KNX_IP', 'SNMP', 'ETHERNET_IP', 'IEC_104', 'DNP3']);

/**
 * The settings of a tag: name, address, type and unit are all a simple one
 * needs; the rest waits closed, with what it holds in a line.
 */
export function TagConfigForm({ tag, tagId = null, patch, problems, gateway, nameRef }: {
    tag: TagFields;
    /** The saved tag, whose readings say what its storage comes to. */
    tagId?: number | null;
    patch: (p: Partial<TagFields>) => void;
    /** What is wrong, once a save was tried. */
    problems: Problems;
    gateway: Pick<Gateway, 'driver_type' | 'connection_config'>;
    nameRef: RefObject<HTMLInputElement | null>;
}) {
    const { t } = useTranslation();
    const driver = gateway.driver_type as string;
    const calculated = isCalculated(driver);
    const numeric = isNumeric(tag.data_type);
    const readOnly = isReadOnlyAddress(driver, tag.code);
    const wrong = (name: FieldName) => problemText(t, problems[name]);
    const inside = (group: TagField['group']) => TAG_FIELDS.some((f) => f.group === group && problems[f.name]);

    const field = (name: FieldName, hint?: string | null, more?: { empty?: string; className?: string }) => {
        const f = tagField(name);
        if (f && !concerns(f, tag.data_type)) return null;
        const said = hint === null ? undefined : t(hint ?? `tagForm.hint.${name}`);
        if (f?.kind === 'bool') return <ToggleRow key={name} label={fieldName(t, name)} hint={said} checked={!!tag[name]} onChange={(v) => patch({ [name]: v })} />;
        return <TagFieldInput key={name} name={name} value={tag[name]} unit={tag.eu_unit} problem={problems[name]} hint={said} {...more} onValueChange={(v) => patch({ [name]: v })} />;
    };
    const pair = 'grid gap-4 sm:grid-cols-2';

    return (
        <div className="space-y-5">
            <div className="grid gap-4 sm:grid-cols-2">
                <Field label={fieldName(t, 'alias')} htmlFor="tag-alias" error={wrong('alias')} className="sm:col-span-2">
                    <Input ref={nameRef} id="tag-alias" value={tag.alias} maxLength={100} autoComplete="off" aria-invalid={!!problems.alias} placeholder={t('tagsPage.alias_placeholder')}
                        onChange={(e) => patch({ alias: e.target.value })} />
                </Field>
                {calculated ? (
                    <Alert variant="info" className="sm:col-span-2">
                        <Info aria-hidden />
                        <p>{t('tagForm.calculated_note')} <Link to="/calculated-tags" className="font-medium text-primary hover:underline">{t('tagForm.calculated_open')}</Link></p>
                    </Alert>
                ) : (
                    <>
                        <Field label={fieldName(t, 'code')} htmlFor="tag-code" error={wrong('code')} className="sm:col-span-2"
                            hint={[t(`tagAddress.${driver}.hint`, { defaultValue: '' }), readOnly && t('tagForm.read_only_address')].filter(Boolean).join(' ')}
                            action={<AddressExamples driver={driver} onPick={(e) => patch({ code: e.code, data_type: e.type, json_path: e.json_path ?? tag.json_path })} />}>
                            <Input id="tag-code" value={tag.code} maxLength={500} className="font-mono" autoComplete="off" spellCheck={false} aria-invalid={!!problems.code}
                                onChange={(e) => patch({ code: e.target.value })} />
                        </Field>
                        {driver === 'MQTT' && (
                            <Field label={fieldName(t, 'json_path')} htmlFor="tag-json_path" optional hint={t('tagForm.hint.json_path')} error={wrong('json_path')} className="sm:col-span-2">
                                <Input id="tag-json_path" value={tag.json_path ?? ''} className="font-mono" autoComplete="off" spellCheck={false} aria-invalid={!!problems.json_path} onChange={(e) => patch({ json_path: e.target.value })} />
                            </Field>
                        )}
                        {field('data_type', null)}
                    </>
                )}
                {tag.data_type !== 'BOOL' && (
                    <Field label={fieldName(t, 'eu_unit')} htmlFor="tag-eu_unit" optional error={wrong('eu_unit')}>
                        <Input id="tag-eu_unit" value={tag.eu_unit} maxLength={32} autoComplete="off" aria-invalid={!!problems.eu_unit} placeholder={t('tagsPage.eu_unit_placeholder')} onChange={(e) => patch({ eu_unit: e.target.value })} />
                    </Field>
                )}
            </div>

            <div className="border-b">
                {!calculated && (
                    <Fold title={t('tags.groups.reading')} summary={readingSummary(t, tag, driver)} keepOpen={inside('reading')}>
                        {field('enabled')}
                        <div className={pair}>
                            {takesScanRate(driver) && field('scan_rate_ms', driver === 'KNX_IP' ? 'tagForm.hint.scan_rate_knx' : undefined, { empty: driver === 'KNX_IP' ? t('tagForm.sum.on_arrival') : undefined })}
                            {field('stale_after_s')}
                            {field('publish_deadband')}
                            {driver === 'MODBUS_TCP' && !['BOOL', 'INT', 'UINT'].includes(tag.data_type) && field('byte_order')}
                        </div>
                    </Fold>
                )}
                {!calculated && tag.data_type !== 'STRING' && (
                    <Fold title={t('tags.groups.conversion')} summary={conversionSummary(t, tag)} keepOpen={inside('conversion')}>
                        {numeric ? (
                            <>
                                <ConversionFields tag={tag} patch={patch} problems={problems} />
                                {tag.scaling_enabled && field('scaling_clamp')}
                                <div className={pair}>
                                    {tag.scaling_enabled && field('scaling_cutoff')}
                                    {field('filter_s')}
                                    {field('raw_fault_low')}
                                    {field('raw_fault_high')}
                                </div>
                            </>
                        ) : field('invert')}
                    </Fold>
                )}
                <Fold title={t('tags.groups.display')} summary={displaySummary(t, tag, numeric)} keepOpen={inside('display')}>
                    <div className="grid gap-4 sm:grid-cols-[minmax(0,1fr)_8rem]">
                        {field('description', undefined)}
                        {field('eu_decimals', null)}
                    </div>
                    {tag.data_type !== 'STRING' && field('value_labels')}
                </Fold>
                <Fold title={t('tags.groups.history')} summary={historySummary(t, tag)} keepOpen={inside('history')}>
                    <TagFormStorage tagId={tagId} value={tag} onChange={patch} />
                    {/* What is wrong with a setting is said under it; this is what only the server found. */}
                    {storageReady(tag) && TAG_FIELDS.filter((f) => f.group === 'history' && problems[f.name]).map((f) => (
                        <p key={f.name} role="alert" className="text-xs font-medium text-status-critical">{fieldName(t, f.name)}: {wrong(f.name)}</p>
                    ))}
                </Fold>
                {!calculated && (
                    <Fold title={t('tags.groups.writing')} summary={writingSummary(t, tag, driver)} keepOpen={inside('writing')}>
                        {readOnly ? <p className="text-sm text-muted-foreground">{t('tagForm.read_only_address')}</p> : (
                            <>
                                {field('write_access', ASKS_THE_GATEWAY.has(driver) && gateway.connection_config?.writes_enabled !== true ? 'tagForm.write_gateway_off' : null)}
                                {tag.write_access !== 'none' && numeric && <div className={pair}>{field('write_min')}{field('write_max')}</div>}
                            </>
                        )}
                    </Fold>
                )}
            </div>
        </div>
    );
}
