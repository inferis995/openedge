/** Goes to the field a form was not accepted for: in the middle, clear of a footer that stays in view. */
export function focusField(id: string): void {
    const field = document.getElementById(id);
    field?.focus({ preventScroll: true });
    field?.scrollIntoView?.({ block: 'center' });
}
