import { useEffect, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Camera, ScanLine, X } from '@/components/icons';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';

// A code read three ways: typed, from a keyboard-wedge scanner (a USB or
// Bluetooth badge or barcode reader types the code and Enter into the
// focused field), or from the phone's camera where the browser has the
// BarcodeDetector API (Chrome on Android). Nothing to install.

interface Detector { detect(source: CanvasImageSource): Promise<{ rawValue: string }[]> }
type DetectorCtor = new (opts: { formats: string[] }) => Detector;

function detectorCtor(): DetectorCtor | null {
    const w = window as unknown as { BarcodeDetector?: DetectorCtor };
    return typeof w.BarcodeDetector === 'function' ? w.BarcodeDetector : null;
}

export function ScanInput({ onCode, placeholder, autoFocus = true, disabled, id, className }: {
    onCode: (code: string) => void; placeholder?: string; autoFocus?: boolean; disabled?: boolean; id?: string; className?: string;
}) {
    const { t } = useTranslation();
    const [value, setValue] = useState('');
    const [camera, setCamera] = useState(false);
    const [camError, setCamError] = useState('');
    const video = useRef<HTMLVideoElement>(null);
    const input = useRef<HTMLInputElement>(null);
    const canScan = !!detectorCtor() && typeof navigator !== 'undefined' && !!navigator.mediaDevices?.getUserMedia;

    const submit = (raw: string) => {
        const code = raw.trim();
        if (!code) return;
        setValue('');
        onCode(code);
        input.current?.focus();
    };

    useEffect(() => {
        if (!camera) return;
        const Ctor = detectorCtor();
        if (!Ctor) return;
        let stream: MediaStream | null = null;
        let stopped = false;
        let timer: number | undefined;
        const detector = new Ctor({ formats: ['qr_code', 'code_128', 'code_39', 'ean_13', 'data_matrix'] });
        navigator.mediaDevices.getUserMedia({ video: { facingMode: 'environment' } }).then((s) => {
            stream = s;
            if (!video.current) return;
            video.current.srcObject = s;
            void video.current.play();
            const tick = async () => {
                if (stopped || !video.current) return;
                try {
                    const found = await detector.detect(video.current);
                    if (found[0]?.rawValue) {
                        setCamera(false);
                        submit(found[0].rawValue);
                        return;
                    }
                } catch { /* a frame not ready yet */ }
                timer = window.setTimeout(tick, 250);
            };
            void tick();
        }).catch(() => setCamError(t('lab.scan.no_camera')));
        return () => {
            stopped = true;
            if (timer) window.clearTimeout(timer);
            stream?.getTracks().forEach((tr) => tr.stop());
        };
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [camera]);

    return (
        <div className={className}>
            <form className="flex gap-2" onSubmit={(e) => { e.preventDefault(); submit(value); }}>
                <div className="relative min-w-0 flex-1">
                    <ScanLine className="pointer-events-none absolute left-3 top-1/2 size-5 -translate-y-1/2 text-muted-foreground" aria-hidden />
                    <Input ref={input} id={id} value={value} onChange={(e) => setValue(e.target.value)} autoFocus={autoFocus} disabled={disabled}
                        autoComplete="off" autoCapitalize="off" spellCheck={false} enterKeyHint="go"
                        placeholder={placeholder ?? t('lab.scan.placeholder')} className="h-12 pl-10 text-base max-sm:h-12" aria-label={placeholder ?? t('lab.scan.placeholder')} />
                </div>
                <Button type="submit" variant="outline" className="h-12 px-5 text-base" disabled={disabled || !value.trim()}>{t('lab.scan.go')}</Button>
                {canScan && (
                    <Button type="button" variant="outline" className="size-12 p-0" onClick={() => { setCamError(''); setCamera((c) => !c); }}
                        aria-pressed={camera} aria-label={t('lab.scan.camera')} title={t('lab.scan.camera')} disabled={disabled}>
                        {camera ? <X className="size-5" aria-hidden /> : <Camera className="size-5" aria-hidden />}
                    </Button>
                )}
            </form>
            {camera && <video ref={video} className="mt-2 aspect-video w-full rounded-md bg-black object-cover" muted playsInline aria-label={t('lab.scan.camera')} />}
            {camError && <p className="mt-1 text-sm text-status-critical" role="alert">{camError}</p>}
        </div>
    );
}
