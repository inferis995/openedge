import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import { Copy } from '@/components/icons';
import { Button } from '@/components/ui/button';
import { PasswordInput } from '@/components/ui/field';
import { Input } from '@/components/ui/input';

/** Without HTTPS the browser gives no clipboard: the text is selected instead, ready for Ctrl+C. */
async function copyFrom(input: HTMLInputElement | null, value: string): Promise<boolean> {
    try {
        await navigator.clipboard.writeText(value);
        return true;
    } catch {
        input?.focus();
        input?.select();
        return false;
    }
}

/**
 * Something to carry elsewhere character by character: a link, a key, an
 * address. `secret` hides it until asked, for a screen others can see.
 */
export function CopyField({ value, label, id = 'copy-field', secret }: { value: string; label: string; id?: string; secret?: boolean }) {
    const { t } = useTranslation();
    const Control = secret ? PasswordInput : Input;
    const copy = async () => {
        const done = await copyFrom(document.getElementById(id) as HTMLInputElement | null, value);
        if (done) toast.success(t('settingsUx.copied')); else toast.info(t('settingsUx.copy_by_hand'));
    };
    return (
        <div className="flex items-center gap-2">
            <div className="min-w-0 flex-1">
                <Control id={id} readOnly value={value} aria-label={label} className="font-mono text-xs" onFocus={(e) => e.target.select()} />
            </div>
            <Button type="button" variant="outline" onClick={() => void copy()} aria-label={`${t('settingsUx.copy')}: ${label}`}>
                <Copy size={16} aria-hidden /> {t('settingsUx.copy')}
            </Button>
        </div>
    );
}
