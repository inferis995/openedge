import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { ChevronDown } from '@/components/icons';
import { Button } from '@/components/ui/button';
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover';
import { cn } from '@/lib/utils';
import { TagList } from './TagList';
import { useCalcTags } from './useCalcTags';

/** A tag chosen from the organization's, by search. */
export function TagPicker({ id, value, onChange }: { id?: string; value?: number; onChange: (id: number) => void }) {
    const { t } = useTranslation();
    const [open, setOpen] = useState(false);
    const selected = useCalcTags().find((tg) => tg.id === value);
    return (
        <Popover open={open} onOpenChange={setOpen}>
            <PopoverTrigger asChild>
                <Button id={id} type="button" variant="outline" className="w-full justify-between border-input px-3 font-normal max-sm:h-11 max-sm:text-base">
                    <span className={cn('truncate', !value && 'text-muted-foreground')}>
                        {selected ? selected.alias || selected.code : value ? `t${value}` : t('rulesPage.choose_tag')}
                    </span>
                    <ChevronDown className="size-4 text-muted-foreground" aria-hidden />
                </Button>
            </PopoverTrigger>
            <PopoverContent className="w-[26rem] max-w-[calc(100vw-2rem)] p-0" align="start" collisionPadding={8}>
                <TagList onPick={(tg) => { onChange(tg.id); setOpen(false); }} />
            </PopoverContent>
        </Popover>
    );
}
