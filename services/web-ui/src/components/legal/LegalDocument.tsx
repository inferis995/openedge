import { Fragment } from 'react';
import { Link, useNavigate } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { ArrowLeft, Printer } from '@/components/icons';
import { Logo } from '@/components/Logo';
import { Button } from '@/components/ui/button';

interface LegalSection {
    title: string;
    /** Paragraphs before the list. */
    body?: string[];
    list?: string[];
    /** Paragraphs after the list. */
    after?: string[];
}

const EMAIL = /([\w.+-]+@[\w-]+\.[\w.]+)/g;
const link = 'text-primary underline underline-offset-4';

/** A paragraph with its e-mail addresses as mailto links. */
function Text({ text }: { text: string }) {
    const parts = text.split(EMAIL);
    return (
        <>
            {parts.map((p, i) => (i % 2 === 1
                ? <a key={i} href={`mailto:${p}`} className={link}>{p}</a>
                : <Fragment key={i}>{p}</Fragment>))}
        </>
    );
}

/**
 * The privacy policy and the terms of service, in the user's language. The
 * text lives in the locale files (legal.<doc>), translated faithfully: the
 * page only lays it out: one column to read, the contents beside it, black
 * on white on paper whatever the theme.
 */
export function LegalDocument({ doc }: { doc: 'privacy' | 'terms' }) {
    const { t } = useTranslation();
    const navigate = useNavigate();
    const sections = t(`legal.${doc}.sections`, { returnObjects: true }) as unknown;
    const list = Array.isArray(sections) ? (sections as LegalSection[]) : [];
    const other = doc === 'privacy' ? 'terms' : 'privacy';
    const id = (i: number) => `legal-${doc}-${i}`;
    // Opened in a tab of its own there is nothing to go back to.
    const back = () => {
        const first = !(window.history.state as { idx?: number } | null)?.idx;
        if (first) navigate('/'); else navigate(-1);
    };
    const contents = (
        <ol className="mt-2 border-l">
            {list.map((s, i) => (
                <li key={i}>
                    {/* Replaces the address, so that Back leaves the document. */}
                    <Link to={{ hash: id(i) }} replace onClick={() => document.getElementById(id(i))?.scrollIntoView({ block: 'start' })}
                        className="flex gap-2 py-1 pl-4 text-muted-foreground hover:text-foreground max-lg:py-2">
                        <span className="w-5 shrink-0 text-right">{i + 1}.</span><span>{s.title}</span>
                    </Link>
                </li>
            ))}
        </ol>
    );
    return (
        <div className="min-h-dvh bg-background text-foreground print:bg-white print:text-black">
            <header className="border-b bg-card print:hidden">
                <div className="mx-auto flex max-w-5xl items-center gap-3 px-4 py-3 sm:px-6">
                    <Button variant="ghost" size="sm" className="-ml-2" onClick={back}>
                        <ArrowLeft className="size-4" aria-hidden /> {t('legal.back')}
                    </Button>
                    <Logo className="mx-auto text-lg max-sm:hidden" markClassName="size-6 text-primary" />
                    <Button variant="outline" size="sm" className="max-sm:ml-auto" onClick={() => window.print()}>
                        <Printer className="size-4" aria-hidden /> {t('legal.print')}
                    </Button>
                </div>
            </header>
            <div className="mx-auto grid max-w-5xl gap-x-12 px-4 py-8 sm:px-6 sm:py-12 lg:grid-cols-[15rem_minmax(0,1fr)] print:block print:p-0">
                <main className="max-w-[72ch] lg:col-start-2 lg:row-start-1">
                    <h1 className="text-3xl font-semibold">{t(`legal.${doc}.title`)}</h1>
                    <p className="mt-2 text-sm text-muted-foreground print:text-black">{t('legal.updated', { date: t(`legal.${doc}.updated`) })}</p>
                    <details className="mt-6 rounded-lg border bg-card px-4 py-3 text-sm lg:hidden print:hidden">
                        <summary className="cursor-pointer font-semibold">{t('legal.contents')}</summary>
                        {contents}
                    </details>
                    <div className="mt-8 space-y-8 text-base leading-relaxed">
                        {list.map((s, i) => (
                            <section key={i} aria-labelledby={id(i)} className="space-y-3">
                                <h2 id={id(i)} className="scroll-mt-6 break-after-avoid text-lg font-semibold">{i + 1}. {s.title}</h2>
                                {s.body?.map((p, j) => <p key={j}><Text text={p} /></p>)}
                                {s.list && (
                                    <ul className="list-disc space-y-1.5 pl-5 marker:text-muted-foreground">
                                        {s.list.map((li, j) => <li key={j} className="break-inside-avoid"><Text text={li} /></li>)}
                                    </ul>
                                )}
                                {s.after?.map((p, j) => <p key={j}><Text text={p} /></p>)}
                            </section>
                        ))}
                    </div>
                </main>
                <nav aria-label={t('legal.contents')} className="text-sm max-lg:mt-12 max-lg:border-t max-lg:pt-6 lg:sticky lg:top-8 lg:col-start-1 lg:row-start-1 lg:self-start print:hidden">
                    <p className="font-semibold max-lg:hidden">{t('legal.contents')}</p>
                    <div className="max-lg:hidden">{contents}</div>
                    <p className="lg:mt-6">{t('legal.see_also')} <Link to={`/${other}`} className={link}>{t(`legal.${other}.title`)}</Link></p>
                </nav>
            </div>
        </div>
    );
}
