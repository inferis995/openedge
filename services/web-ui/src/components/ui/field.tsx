import { forwardRef, useState, type ComponentPropsWithoutRef, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { Eye, EyeOff } from '@/components/icons';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { cn } from '@/lib/utils';

/**
 * A field of a form: its name above, the control, and under it either what to
 * write there or what is wrong with it.
 */
export function Field({ label, htmlFor, hint, error, optional, action, children, className }: {
    label: ReactNode;
    htmlFor?: string;
    /** What to write, or what happens: under the control. */
    hint?: ReactNode;
    /** What is wrong and how to put it right: takes the place of the hint. */
    error?: ReactNode;
    /** Says "optional" next to the name. Required fields say nothing: most are. */
    optional?: boolean;
    /** At the end of the name's line: a link, a small button. */
    action?: ReactNode;
    children: ReactNode;
    className?: string;
}) {
    const { t } = useTranslation();
    return (
        <div className={cn('grid grid-cols-[minmax(0,1fr)] content-start gap-1.5', className)}>
            <div className="flex items-baseline justify-between gap-3">
                <Label htmlFor={htmlFor}>
                    {label}{optional && <span className="font-normal text-muted-foreground"> ({t('common.optional')})</span>}
                </Label>
                {action}
            </div>
            {children}
            {error
                ? <p role="alert" className="text-xs font-medium text-status-critical">{error}</p>
                : hint && <p className="text-xs text-muted-foreground">{hint}</p>}
        </div>
    );
}

/** Why the form was not accepted, above its button. */
export function FormError({ children, className }: { children?: ReactNode; className?: string }) {
    if (!children) return null;
    return (
        <p role="alert" className={cn('border-l-4 border-signal-critical bg-status-critical/8 px-3 py-2 text-sm font-medium text-status-critical', className)}>
            {children}
        </p>
    );
}

/** A password field with the eye that shows what is being typed. */
export const PasswordInput = forwardRef<HTMLInputElement, ComponentPropsWithoutRef<'input'>>(({ className, ...props }, ref) => {
    const { t } = useTranslation();
    const [show, setShow] = useState(false);
    return (
        <div className="relative">
            <Input ref={ref} type={show ? 'text' : 'password'} className={cn('pr-11', className)} {...props} />
            <button type="button" onClick={() => setShow((v) => !v)} aria-pressed={show}
                aria-label={t(show ? 'mobile.login.hide_password' : 'mobile.login.show_password')}
                className="absolute right-0 top-0 flex h-full w-11 items-center justify-center text-muted-foreground hover:text-foreground">
                {show ? <EyeOff size={18} /> : <Eye size={18} />}
            </button>
        </div>
    );
});
PasswordInput.displayName = 'PasswordInput';
