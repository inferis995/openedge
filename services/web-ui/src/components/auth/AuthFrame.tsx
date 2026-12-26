import type { ReactNode } from 'react';
import { Logo } from '@/components/Logo';

/** An instrument on the diagram: what it measures over its number (ISA-5.1). */
function Instrument({ x, y, kind, n }: { x: number; y: number; kind: string; n: string }) {
    return (
        <g transform={`translate(${x} ${y})`}>
            <circle r="21" className="fill-sidebar" />
            <path d="M-21 0H21" strokeWidth="1" />
            <text y="-5.5" textAnchor="middle" fontSize="12" stroke="none" className="fill-sidebar-muted">{kind}</text>
            <text y="14" textAnchor="middle" fontSize="12" stroke="none" className="fill-sidebar-muted">{n}</text>
        </g>
    );
}

/**
 * A piece of plant as its own people draw it, a P&ID: vessel, pump, valve,
 * exchanger. The dashed lines are the signals of the instruments; they meet
 * in one point and one line leaves it. That line is the product.
 */
function PlantDrawing({ className }: { className?: string }) {
    return (
        <svg viewBox="0 0 600 560" className={className} fill="none" stroke="currentColor" strokeWidth="1.6" aria-hidden focusable="false">
            {/* Vessel, with its level */}
            <path d="M70 130c0-34 120-34 120 0v170c0 34-120 34-120 0Z" />
            <path d="M70 205h120" strokeWidth="1" />
            <path d="M94 216h72M106 226h48M118 236h24" strokeWidth="1" />
            <path d="M130 60v44M130 60H40" />
            {/* Down to the pump */}
            <path d="M130 326v64" />
            <circle cx="130" cy="416" r="26" />
            <path d="M112 397.500 156 416 112 434.500" />
            {/* The valve, with its actuator */}
            <path d="M156 416h54M250 416h48" />
            <path d="M210 403v26l40-26v26Z" />
            <path d="M230 416v-24M218 392c0-14 24-14 24 0Z" />
            {/* The exchanger */}
            <circle cx="326" cy="416" r="28" />
            <path d="M298 416h12l8-13 14 26 8-13h14" />
            <path d="M326 444v52M326 388v-34" strokeWidth="1" />
            <path d="M354 416h56v-96" />
            {/* The second vessel, stirred */}
            <path d="M350 190h120v104c0 34-120 34-120 0Z" />
            <path d="M410 150v104M382 254h56M382 246v16M438 246v16" />
            <rect x="396" y="126" width="28" height="24" />
            {/* The signals */}
            <g strokeDasharray="5 5" strokeWidth="1.2">
                <path d="M190 170h34M266 170h34v-90h200" />
                <path d="M180 416v68M180 526v14h320M500 80v460" />
                <path d="M470 230h10" />
                <path d="M256 342v-22M230 379v-14" stroke="none" />
            </g>
            <Instrument x={245} y={170} kind="LT" n="101" />
            <Instrument x={180} y={505} kind="PT" n="102" />
            <g strokeDasharray="5 5" strokeWidth="1.2"><path d="M470 240h30" /></g>
            {/* Where they meet, and the line that leaves */}
            <g className="text-sidebar-primary" stroke="currentColor">
                <rect x="484" y="292" width="32" height="32" rx="4" className="fill-sidebar" strokeWidth="2.500" />
                <path d="M500 308H600" strokeWidth="4.500" />
            </g>
        </svg>
    );
}

/**
 * The pages before signing in: sign-in, second factor, forgotten password,
 * invitation. The form on the right; on the left, where there is room, the
 * drawing. On a phone only the name and the form.
 */
export function AuthFrame({ title, description, children }: { title: ReactNode; description?: ReactNode; children: ReactNode }) {
    return (
        <div className="grid min-h-dvh bg-card lg:grid-cols-[minmax(0,1fr)_minmax(30rem,42%)]">
            <div className="relative hidden flex-col justify-between overflow-hidden bg-sidebar p-10 text-sidebar-foreground lg:flex">
                <Logo className="text-2xl" markClassName="size-8 text-sidebar-primary" />
                <PlantDrawing className="ml-auto mr-[-2.5rem] w-[min(100%+2.500rem,46rem)] text-sidebar-muted/70" />
                <span aria-hidden />
            </div>
            <main className="flex flex-col items-center px-5 pb-[max(1.5rem,env(safe-area-inset-bottom))] pt-[max(1.5rem,env(safe-area-inset-top))] sm:justify-center sm:px-10">
                <div className="w-full max-w-sm">
                    <Logo className="mb-10 text-xl lg:hidden" markClassName="size-7 text-primary" />
                    <h1 className="text-2xl font-semibold">{title}</h1>
                    {description && <p className="mt-1 text-sm text-muted-foreground">{description}</p>}
                    <div className="mt-7">{children}</div>
                </div>
            </main>
        </div>
    );
}
