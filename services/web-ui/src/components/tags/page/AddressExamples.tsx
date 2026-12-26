import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Button } from '@/components/ui/button';
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover';
import { driverLabel } from '@/lib/gatewayDrivers';
import { ADDRESS_EXAMPLES, type AddressExample } from '../addresses';

/** How an address is written on the tag's driver; the one touched fills the form in. */
export function AddressExamples({ driver, onPick }: { driver: string; onPick: (e: AddressExample) => void }) {
    const { t } = useTranslation();
    const [open, setOpen] = useState(false);
    const examples = ADDRESS_EXAMPLES[driver];
    if (!examples) return null;
    return (
        // Modal: a dialog around it would otherwise keep the wheel for itself.
        <Popover modal open={open} onOpenChange={setOpen}>
            <PopoverTrigger asChild><Button type="button" variant="link" size="sm" className="h-auto p-0 text-xs">{t('tagForm.examples')}</Button></PopoverTrigger>
            <PopoverContent align="end" className="max-h-80 w-96 overflow-y-auto p-0">
                <div className="border-b px-4 py-3">
                    <p className="text-sm font-semibold">{t('tagForm.examples_title', { driver: driverLabel(driver) })}</p>
                    <p className="text-xs text-muted-foreground">{t('tagForm.examples_use')}</p>
                </div>
                <ul className="py-1">
                    {examples.map((e) => (
                        <li key={e.key}>
                            <button type="button" className="block w-full px-4 py-2 text-left hover:bg-accent focus-visible:-outline-offset-2"
                                onClick={() => { onPick(e); setOpen(false); }}>
                                <span className="block font-mono text-xs font-medium wrap-anywhere">{e.code}{e.json_path && <span className="text-muted-foreground"> {e.json_path}</span>}</span>
                                <span className="block text-xs text-muted-foreground">{t(`tagAddress.${driver}.${e.key}`)}, {e.type}</span>
                            </button>
                        </li>
                    ))}
                </ul>
            </PopoverContent>
        </Popover>
    );
}
