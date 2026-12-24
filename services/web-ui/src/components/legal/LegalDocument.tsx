import { Fragment } from 'react';
import { ArrowLeft } from '@/components/icons';
import { useNavigate } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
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

/** A paragraph with its e-mail addresses as mailto links. */
function Text({ text }: { text: string }) {
    const parts = text.split(EMAIL);
    return (
        <>
            {parts.map((p, i) => (i % 2 === 1
                ? <a key={i} href={`mailto:${p}`} className="underline">{p}</a>
                : <Fragment key={i}>{p}</Fragment>))}
        </>
    );
}

/**
 * The privacy policy and the terms of service, in the user's language. The
 * text lives in the locale files (legal.<doc>), translated faithfully: the
 * page only lays it out.
 */
export function LegalDocument({ doc }: { doc: 'privacy' | 'terms' }) {
    const { t } = useTranslation();
    const navigate = useNavigate();
    const sections = t(`legal.${doc}.sections`, { returnObjects: true }) as unknown;
    const list = Array.isArray(sections) ? (sections as LegalSection[]) : [];
    return (
        <div className="min-h-screen bg-background text-foreground">
            <main className="mx-auto max-w-3xl px-4 py-10 sm:px-6 sm:py-12">
                <Button variant="ghost" size="sm" className="mb-8 gap-2" onClick={() => navigate(-1)}>
                    <ArrowLeft className="size-4" aria-hidden /> {t('legal.back')}
                </Button>
                <h1 className="mb-2 text-3xl font-semibold">{t(`legal.${doc}.title`)}</h1>
                <p className="mb-8 text-sm text-muted-foreground">{t('legal.updated', { date: t(`legal.${doc}.updated`) })}</p>
                <div className="max-w-none space-y-6 text-sm leading-relaxed text-foreground/80">
                    {list.map((s, i) => (
                        <section key={i} aria-labelledby={`legal-${doc}-${i}`}>
                            <h2 id={`legal-${doc}-${i}`} className="mb-2 text-lg font-semibold text-foreground">{i + 1}. {s.title}</h2>
                            {s.body?.map((p, j) => <p key={j} className={j > 0 ? 'mt-2' : ''}><Text text={p} /></p>)}
                            {s.list && (
                                <ul className="mt-2 list-inside list-disc space-y-1">
                                    {s.list.map((li, j) => <li key={j}><Text text={li} /></li>)}
                                </ul>
                            )}
                            {s.after?.map((p, j) => <p key={j} className="mt-2"><Text text={p} /></p>)}
                        </section>
                    ))}
                </div>
            </main>
        </div>
    );
}
