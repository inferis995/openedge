import { Component, ErrorInfo, ReactNode } from 'react';
import { Button } from '@/components/ui/button';
import i18n from '@/i18n';

interface Props {
    children: ReactNode;
}

interface State {
    hasError: boolean;
    error?: Error;
}

/** What the browser said, for whoever is asked for help. */
const ErrorText = ({ error }: { error?: Error }) => (error?.message
    ? <pre className="max-h-40 overflow-auto whitespace-pre-wrap break-words rounded-md border bg-muted px-3 py-2 text-xs">{error.message}</pre>
    : null);

export class ErrorBoundary extends Component<Props, State> {
    state: State = { hasError: false };

    static getDerivedStateFromError(error: Error): State {
        return { hasError: true, error };
    }

    componentDidCatch(error: Error, info: ErrorInfo) {
        console.error('[ErrorBoundary]', error, info.componentStack);
    }

    render() {
        if (this.state.hasError) {
            return (
                <main className="flex min-h-dvh w-full bg-background p-6 text-foreground">
                    <div className="m-auto w-full max-w-lg space-y-5">
                        <div className="space-y-2">
                            <h1 className="text-2xl font-semibold">{i18n.t('errorBoundary.title')}</h1>
                            <p className="text-sm text-muted-foreground">{i18n.t('errorBoundary.desc')}</p>
                        </div>
                        <ErrorText error={this.state.error} />
                        <div className="flex flex-wrap gap-2">
                            <Button onClick={() => window.location.reload()}>{i18n.t('errorBoundary.reload')}</Button>
                            <Button variant="outline" onClick={() => this.setState({ hasError: false })}>{i18n.t('common.retry')}</Button>
                        </div>
                        <p className="text-sm text-muted-foreground">
                            {i18n.t('errorBoundary.support')} <a href="mailto:support@openedge.io" className="text-primary underline underline-offset-4">support@openedge.io</a>
                        </p>
                    </div>
                </main>
            );
        }
        return this.props.children;
    }
}

interface PageProps {
    children: ReactNode;
    /** Where the user is: going elsewhere clears the error. */
    resetKey: string;
    /** For the screens nobody stands in front of (wall displays): try again
     *  by itself after so many milliseconds. */
    retryEvery?: number;
}

/** Around each page: a page that breaks shows this in its own place, and the
 *  menu, the header and every other page go on working. */
export class PageErrorBoundary extends Component<PageProps, State> {
    state: State = { hasError: false };
    private timer?: ReturnType<typeof setTimeout>;

    static getDerivedStateFromError(error: Error): State {
        return { hasError: true, error };
    }

    componentDidCatch(error: Error, info: ErrorInfo) {
        console.error('[ErrorBoundary]', this.props.resetKey, error, info.componentStack);
        if (this.props.retryEvery) {
            clearTimeout(this.timer);
            this.timer = setTimeout(this.retry, this.props.retryEvery);
        }
    }

    componentDidUpdate(prev: PageProps) {
        if (this.state.hasError && prev.resetKey !== this.props.resetKey) this.retry();
    }

    componentWillUnmount() {
        clearTimeout(this.timer);
    }

    retry = () => {
        clearTimeout(this.timer);
        this.setState({ hasError: false, error: undefined });
    };

    render() {
        if (!this.state.hasError) return this.props.children;
        return (
            <div role="alert" className="flex min-h-[50vh] w-full p-4 text-foreground sm:p-6">
                <div className="m-auto w-full max-w-lg space-y-5">
                    <div className="space-y-2">
                        <h1 className="text-xl font-semibold">{i18n.t('errorBoundary.pageTitle')}</h1>
                        <p className="text-sm text-muted-foreground">
                            {i18n.t(this.props.retryEvery ? 'errorBoundary.pageAuto' : 'errorBoundary.pageDesc')}
                        </p>
                    </div>
                    <ErrorText error={this.state.error} />
                    <div className="flex flex-wrap gap-2">
                        <Button onClick={this.retry}>{i18n.t('common.retry')}</Button>
                        <Button variant="outline" onClick={() => window.location.reload()}>{i18n.t('errorBoundary.reload')}</Button>
                    </div>
                </div>
            </div>
        );
    }
}
