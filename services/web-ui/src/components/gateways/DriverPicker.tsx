import { useTranslation } from 'react-i18next';
import { Field } from '@/components/ui/field';
import { Select, SelectContent, SelectGroup, SelectItem, SelectLabel, SelectTrigger, SelectValue } from '@/components/ui/select';
import { DRIVER_GROUPS, driverLabel, type DriverType } from '@/lib/gatewayDrivers';
import { cn } from '@/lib/utils';

/**
 * Which protocol the device speaks: every driver in sight by family, next to
 * the fields it asks for; on a phone, one field with the same groups.
 */
export function DriverPicker({ value, onChange, className }: { value: DriverType; onChange: (d: DriverType) => void; className?: string }) {
    const { t } = useTranslation();
    return (
        <div className={className}>
            <Field label={t('gatewaysPage.driver_type')} htmlFor="driver-select" className="md:hidden">
                <Select value={value} onValueChange={(v) => onChange(v as DriverType)}>
                    <SelectTrigger id="driver-select"><SelectValue placeholder={t('gatewaysPage.select_driver')}>{driverLabel(value)}</SelectValue></SelectTrigger>
                    <SelectContent>
                        {DRIVER_GROUPS.map((g) => (
                            <SelectGroup key={g.family}>
                                <SelectLabel className="text-xs font-normal text-muted-foreground">{t(`plantWizard.family_${g.family}`)}</SelectLabel>
                                {g.drivers.map((d) => <SelectItem key={d.type} value={d.type}>{d.label}</SelectItem>)}
                            </SelectGroup>
                        ))}
                    </SelectContent>
                </Select>
            </Field>
            <div role="group" aria-label={t('gatewaysPage.driver_type')} className="hidden space-y-3 md:block">
                {DRIVER_GROUPS.map((g) => (
                    <div key={g.family}>
                        <p className="border-l-2 border-transparent px-3 pb-1 text-xs text-muted-foreground">{t(`plantWizard.family_${g.family}`)}</p>
                        {g.drivers.map((d) => (
                            <button key={d.type} type="button" aria-pressed={value === d.type} data-testid={`driver-${d.type}`}
                                onClick={() => onChange(d.type)}
                                className={cn('block w-full border-l-2 px-3 py-1 text-left text-sm focus-visible:-outline-offset-2',
                                    value === d.type ? 'border-primary bg-primary/10 font-medium text-primary' : 'border-transparent hover:bg-accent')}>
                                {d.label}
                            </button>
                        ))}
                    </div>
                ))}
            </div>
        </div>
    );
}
