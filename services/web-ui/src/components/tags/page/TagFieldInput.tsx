import type { ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { Field } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { NativeSelect } from '@/components/ui/native-select';
import type { TagFields } from '@/types';
import { fieldName, problemText, tagField, type FieldName, type Problem } from '../tagFields';
import { LabelsEditor } from './LabelsEditor';
import { NumberInput } from './NumberInput';
import { PointsEditor } from './PointsEditor';
import { WithUnit } from './WithUnit';

/** The control of one field of a tag, as its kind asks for: the form and the bulk change show the same. */
export function TagFieldInput({ name, label, value, unit, onValueChange, problem, hint, empty, className, id = `tag-${name}` }: {
    name: FieldName;
    /** In place of the field's name. */
    label?: string;
    value: TagFields[FieldName];
    /** The tag's own unit. */
    unit?: string;
    onValueChange: (v: TagFields[FieldName]) => void;
    problem?: Problem;
    hint?: ReactNode;
    /** What an empty field means, when it is not what tags.empty says. */
    empty?: string;
    className?: string;
    id?: string;
}) {
    const { t } = useTranslation();
    const f = tagField(name);
    const after = f?.unit === 'unit' ? unit : f?.unit === 'raw' ? undefined : f?.unit;
    const control = () => {
        switch (f?.kind) {
            case 'number': case 'integer':
                return (
                    <WithUnit unit={after}>
                        <NumberInput id={id} value={value as number | null} factor={f.factor} aria-invalid={!!problem}
                            placeholder={f.empty ? empty ?? t(`tags.empty.${name}`) : undefined} onValueChange={onValueChange} />
                    </WithUnit>
                );
            case 'choice': case 'bool': {
                const bool = f.kind === 'bool';
                return (
                    <NativeSelect id={id} className="w-full" value={String(value)} aria-invalid={!!problem} onChange={(e) => onValueChange(bool ? e.target.value === 'true' : e.target.value)}>
                        {(bool ? ['true', 'false'] : f.choices ?? []).map((c) => (
                            <option key={c} value={c}>
                                {bool ? t(c === 'true' ? 'common.yes' : 'common.no')
                                    : name === 'data_type' ? `${c}, ${t(`tags.types.${c}`)}`
                                        : c ? t(`tags.choices.${name}.${c}`) : t(`tags.empty.${name}`)}
                            </option>
                        ))}
                    </NativeSelect>
                );
            }
            case 'labels': return <LabelsEditor id={id} labels={(value as Record<string, string>) ?? {}} invalid={!!problem} onChange={onValueChange} />;
            case 'points': return <PointsEditor id={id} points={(value as [number, number][]) ?? []} unit={unit} invalid={!!problem} onChange={onValueChange} />;
            default: return <Input id={id} value={String(value ?? '')} maxLength={f?.max} aria-invalid={!!problem} onChange={(e) => onValueChange(e.target.value)} />;
        }
    };
    return (
        <Field label={label ?? fieldName(t, name)} htmlFor={f?.kind === 'labels' || f?.kind === 'points' ? undefined : id} className={className}
            hint={hint} error={problemText(t, problem)}>
            {control()}
        </Field>
    );
}
