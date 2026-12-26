import type { ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { timeZoneNames } from '@/components/settings/timezones';
import { Field, PasswordInput } from '@/components/ui/field';
import { Segmented } from '@/components/ui/filters';
import { Input } from '@/components/ui/input';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import { Textarea } from '@/components/ui/textarea';
import { fieldsInUse, isSet, pairFields, placeOf, reader } from '@/lib/gatewayConfig';
import type { Connection, DriverType, FieldSpec, Get } from '@/lib/gatewayFields';
import { FieldGrid, Fold, FormSection, NumberInput, ToggleList, ToggleRow } from './formParts';
import MqttDecoderSection from './MqttDecoderSection';
import { OpcUaCertificate } from './OpcUaCertificate';

const SIZE = { wide: 'col-span-2 sm:col-span-4', most: 'col-span-2 sm:col-span-3', half: 'col-span-2', one: '' };
const sizeOf = (f: FieldSpec) => f.size ?? (f.kind === 'number' ? 'one' : f.kind === 'segments' ? 'wide' : 'half');
const ZONES = 'gateway-time-zones';

/** Names, explanations and choices of a driver's settings; the ones every driver shares are in `common`. */
function useFieldText(driver: string) {
    const { t } = useTranslation();
    return (suffix: string, fallback = '') =>
        t([`gatewayFields.${driver}.${suffix}`, `gatewayFields.common.${suffix}`], { defaultValue: fallback });
}

/** One setting: its control, with what the driver takes when it is left empty in grey. */
function Setting({ driver, field: f, id, value, get, error, onChange }: {
    driver: string;
    field: FieldSpec;
    id: string;
    value: unknown;
    get: Get;
    error?: string;
    onChange: (v: unknown) => void;
}) {
    const text = useFieldText(driver);
    const name = f.name?.(get) ?? f.key;
    const label = text(name);
    const shown = value === undefined || value === null ? '' : String(value);
    const chosen = String(get(f.key) ?? '');
    const hint = text(`${name}_hint_${chosen}`) || text(`${name}_hint`);
    const byDefault = value === undefined || value === '' ? get(f.key) : undefined;
    const placeholder = text(`${name}_ph`) || String(byDefault || byDefault === 0 ? byDefault : (typeof f.example === 'function' ? f.example(get) : f.example) ?? '');
    const required = typeof f.required === 'function' ? f.required(get) : f.required;
    const optional = !required && f.default === undefined && placeOf(f, get) !== 'advanced' && f.kind !== 'number';
    const control = { id, value: shown, placeholder, 'aria-invalid': !!error, spellCheck: false };
    const write = (e: { target: { value: string } }) => onChange(e.target.value);

    // What is chosen keeps the type the driver reads.
    const pick = (v: string) => onChange(f.options?.find((o) => String(o) === v));
    const options = (f.options ?? []).map((o) => ({ value: String(o), label: text(`${name}_${o}`, String(o)) }));

    return (
        <Field label={label} htmlFor={f.kind === 'segments' ? undefined : id} hint={hint} error={error} optional={optional} className={SIZE[sizeOf(f)]}>
            {f.kind === 'segments' ? (
                <Segmented value={chosen} onValueChange={pick} label={label} className="w-full sm:w-fit" options={options} />
            ) : f.kind === 'choice' ? (
                <Select value={chosen} onValueChange={pick}>
                    <SelectTrigger id={id} aria-invalid={!!error}><SelectValue /></SelectTrigger>
                    <SelectContent>{options.map((o) => <SelectItem key={o.value} value={o.value}>{o.label}</SelectItem>)}</SelectContent>
                </Select>
            ) : f.kind === 'number' ? (
                <NumberInput {...control} unit={f.unit} onChange={(e) => onChange(e.target.value === '' ? '' : Number(e.target.value))} />
            ) : f.kind === 'lines' || f.kind === 'list' ? (
                <Textarea {...control} rows={3} className="min-h-0 font-mono text-xs" onChange={write} />
            ) : f.kind === 'secret' ? (
                <PasswordInput {...control} autoComplete="new-password" onChange={write} />
            ) : (
                <Input {...control} autoComplete="off" list={f.kind === 'zone' ? ZONES : undefined} onChange={write} />
            )}
        </Field>
    );
}

/** Some settings of a driver on their own, as the address that tells one device from another. */
export function SettingFields({ driver, fields, value, onChange, errors = {} }: {
    driver: string;
    fields: FieldSpec[];
    value: Connection;
    onChange: (c: Connection) => void;
    errors?: Record<string, string>;
}) {
    const get = reader(driver, value);
    return (
        <FieldGrid>
            {fields.map((f) => (
                <Setting key={f.key} driver={driver} field={f} id={`gw-${f.key}`} value={value[f.key]} get={get} error={errors[f.key]}
                    onChange={(v) => onChange({ ...value, [f.key]: v })} />
            ))}
        </FieldGrid>
    );
}

/**
 * How to reach the device and speak with it: the settings of one driver, from
 * lib/gatewayFields. The gateway form and the new-plant wizard show the same.
 */
export function ConnectionFields({ driver, value, onChange, errors = {}, scan, switches, gatewayId, children }: {
    driver: DriverType;
    value: Connection;
    onChange: (c: Connection) => void;
    /** What is wrong, by setting; the second device's are backup.<setting>. */
    errors?: Record<string, string>;
    /** The gateway's own fields that belong here: how often it is read, and its switches. */
    scan?: ReactNode;
    switches?: ReactNode;
    /** The saved gateway, when editing. */
    gatewayId?: number;
    /** What follows the advanced settings, in the same list of folds. */
    children?: ReactNode;
}) {
    const { t } = useTranslation();
    const text = useFieldText(driver);
    const get = reader(driver, value);
    const fields = fieldsInUse(driver, value);
    const at = (place: ReturnType<typeof placeOf>) => fields.filter((f) => !f.under && placeOf(f, get) === place);

    // The fields in the grid, then the switches; what depends on a switch is under it.
    const settings = (these: FieldSpec[], more?: ReactNode, rows?: ReactNode): ReactNode => {
        const inGrid = these.filter((f) => f.kind !== 'flag');
        const flags = these.filter((f) => f.kind === 'flag');
        return (
            <>
                {(inGrid.length > 0 || more) && (
                    <FieldGrid>
                        {inGrid.map((f) => (
                            <Setting key={f.key} driver={driver} field={f} id={`gw-${f.key}`} value={value[f.key]} get={get} error={errors[f.key]}
                                onChange={(v) => onChange({ ...value, [f.key]: v })} />
                        ))}
                        {more}
                    </FieldGrid>
                )}
                {(flags.length > 0 || rows) && (
                    <ToggleList>
                        {flags.map((f) => {
                            const inside = fields.filter((x) => x.under === f.key);
                            return (
                                <ToggleRow key={f.key} label={text(f.key)} hint={text(`${f.key}_hint`)} checked={get(f.key) === true}
                                    onChange={(on) => onChange({ ...value, [f.key]: on })}>
                                    {inside.length > 0 && settings(inside)}
                                </ToggleRow>
                            );
                        })}
                        {rows}
                    </ToggleList>
                )}
            </>
        );
    };

    const second = typeof value.backup === 'object' && value.backup !== null ? (value.backup as Connection) : null;
    const pair = pairFields(driver, value);
    const both = reader(driver, { ...value, ...second });
    const setSecond = (backup: Connection | undefined) => {
        const c = { ...value, backup };
        if (!backup) delete c.backup;
        onChange(c);
    };
    const writeSecond = (key: string, v: unknown) => {
        const backup = { ...second, [key]: v };
        if (v === '') delete backup[key]; // left empty it is the first one's
        setSecond(backup);
    };

    const security = at('security');
    const advanced = at('advanced');
    const note = text('note');
    const certificate = driver === 'OPC_UA' && (get('security_mode') !== 'None' || get('auth_mode') === 'Certificate');
    const wrong = (key: string) => key.startsWith('backup.') || advanced.some((f) => f.key === key || f.key === fields.find((x) => x.key === key)?.under);

    return (
        <>
            {fields.some((f) => f.kind === 'zone') && <datalist id={ZONES}>{timeZoneNames().map((z) => <option key={z} value={z} />)}</datalist>}
            <FormSection title={t('gatewaysPage.section_connection')}>
                {settings(at(undefined), (
                    <>
                        {scan}
                        {note && <p className="col-span-2 text-xs text-muted-foreground sm:col-span-4">{note}</p>}
                    </>
                ), switches)}
            </FormSection>
            {security.length > 0 && (
                <FormSection title={t('gatewaysPage.section_security')}>
                    {settings(security)}
                    {certificate && <OpcUaCertificate gatewayId={gatewayId} />}
                </FormSection>
            )}
            {driver === 'MQTT' && <MqttDecoderSection value={value} onChange={onChange}>{settings(at('message'))}</MqttDecoderSection>}
            <div>
                <Fold key={driver} title={t('gatewaysPage.advanced')}
                    summary={[...advanced.map((f) => text(f.key)), pair.length > 0 && text('backup')].filter(Boolean).join(', ')}
                    defaultOpen={!!second || advanced.some((f) => isSet(f, value))} keepOpen={Object.keys(errors).some(wrong)}>
                    {settings(advanced, undefined, pair.length > 0 && (
                        <ToggleRow label={text('backup')} hint={text('backup_hint')} checked={!!second} onChange={(on) => setSecond(on ? {} : undefined)}>
                            {second && (
                                <FieldGrid>
                                    {pair.map((f) => (
                                        <Setting key={f.key} driver={driver} field={{ ...f, required: true, default: undefined, example: String(get(f.key) ?? '') }}
                                            id={`gw-backup-${f.key}`} value={second[f.key]} get={both}
                                            error={errors[`backup.${f.key}`]} onChange={(v) => writeSecond(f.key, v)} />
                                    ))}
                                </FieldGrid>
                            )}
                        </ToggleRow>
                    ))}
                </Fold>
                {children}
            </div>
        </>
    );
}
