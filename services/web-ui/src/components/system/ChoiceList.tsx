import { useId } from 'react';
import { RadioGroup, RadioGroupItem } from '@/components/ui/radio-group';

/** One choice among a few that each need a line of explanation. */
export function ChoiceList<T extends string>({ value, onValueChange, options, label }: {
    value: T;
    onValueChange: (v: T) => void;
    options: { value: T; label: string; description: string }[];
    /** What is being chosen, for a screen reader. */
    label: string;
}) {
    const id = useId();
    return (
        <RadioGroup value={value} onValueChange={(v) => onValueChange(v as T)} aria-label={label} className="gap-3">
            {options.map((o) => (
                <label key={o.value} htmlFor={`${id}-${o.value}`} className="flex cursor-pointer items-start gap-3">
                    <RadioGroupItem value={o.value} id={`${id}-${o.value}`} className="mt-0.5" />
                    <span className="min-w-0">
                        <span className="block text-sm font-medium">{o.label}</span>
                        <span className="block text-sm text-muted-foreground">{o.description}</span>
                    </span>
                </label>
            ))}
        </RadioGroup>
    );
}
