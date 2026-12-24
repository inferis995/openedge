import { Component, ErrorInfo, ReactNode } from 'react';
import { AlertTriangle } from '@/components/icons';
import { Button } from '@/components/ui/button';
import i18n from '@/i18n';

interface Props {
    children: ReactNode;
}

interface State {
    hasError: boolean;
    error?: Error;
}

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
                <div className="flex h-screen w-full flex-col items-center justify-center gap-4 bg-background text-foreground">
                    <AlertTriangle className="h-12 w-12 text-destructive" />
                    <h1 className="text-xl font-semibold">{i18n.t('errorBoundary.title')}</h1>
                    <p className="text-sm text-muted-foreground max-w-sm text-center">
                        {i18n.t('errorBoundary.desc')}
                    </p>
                    {this.state.error && (
                        <pre className="text-xs bg-muted rounded p-3 max-w-lg overflow-auto text-muted-foreground">
                            {this.state.error.message}
                        </pre>
                    )}
                    <div className="flex gap-2">
                        <Button onClick={() => window.location.reload()}>{i18n.t('errorBoundary.reload')}</Button>
                        <Button variant="outline" onClick={() => this.setState({ hasError: false })}>{i18n.t('common.retry')}</Button>
                    </div>
                    <p className="text-xs text-muted-foreground mt-2">
                        {i18n.t('errorBoundary.support')} <a href="mailto:support@openedge.io" className="underline">support@openedge.io</a>
                    </p>
                </div>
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
            <div role="alert" className="flex min-h-[50vh] w-full flex-col items-center justify-center gap-4 p-6 text-foreground">
                <AlertTriangle className="h-10 w-10 text-destructive" aria-hidden />
                <h1 className="text-lg font-semibold">{i18n.t('errorBoundary.pageTitle')}</h1>
                <p className="max-w-md text-center text-sm text-muted-foreground">
                    {i18n.t(this.props.retryEvery ? 'errorBoundary.pageAuto' : 'errorBoundary.pageDesc')}
                </p>
                {this.state.error?.message && (
                    <pre className="max-w-lg overflow-auto rounded bg-muted p-3 text-xs text-muted-foreground">
                        {this.state.error.message}
                    </pre>
                )}
                <div className="flex gap-2">
                    <Button onClick={this.retry}>{i18n.t('common.retry')}</Button>
                    <Button variant="outline" onClick={() => window.location.reload()}>{i18n.t('errorBoundary.reload')}</Button>
                </div>
            </div>
        );
    }
}
