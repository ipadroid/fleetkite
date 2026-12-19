import { useCallback, useEffect, useLayoutEffect, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import { ConfirmDialog, type ConfirmDialogProps } from './ConfirmDialog';

type Confirmation = Pick<ConfirmDialogProps, 'title' | 'message' | 'confirmLabel' | 'danger'>;

// Render outside the page (including hidden terminals and scrollable tables).
// Only the dialog should receive shortcuts while the decision is pending.
function ConfirmationLayer({ options, finish }: { options: Confirmation; finish: (accepted: boolean) => void }) {
  const layer = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    const previous = document.activeElement;
    const root = document.getElementById('root');
    const wasInert = root?.hasAttribute('inert');
    root?.setAttribute('inert', '');
    layer.current?.querySelector<HTMLButtonElement>('.modal-footer button')?.focus();
    return () => {
      if (!wasInert) root?.removeAttribute('inert');
      if (previous instanceof HTMLElement && previous.isConnected) previous.focus();
    };
  }, []);

  return createPortal(
    <div ref={layer} onKeyDown={event => {
      event.stopPropagation();
      if (event.key === 'Escape') finish(false);
    }}>
      <ConfirmDialog open {...options} onCancel={() => finish(false)} onConfirm={() => finish(true)} />
    </div>,
    document.body,
  );
}

export function useConfirmation() {
  const [options, setOptions] = useState<Confirmation>();
  const pending = useRef<(accepted: boolean) => void>();
  const requestConfirm = useCallback((next: Confirmation): Promise<boolean> => {
    if (pending.current) return Promise.resolve(false);
    return new Promise(resolve => {
      pending.current = resolve;
      setOptions(next);
    });
  }, []);
  const finish = useCallback((accepted: boolean) => {
    const resolve = pending.current;
    pending.current = undefined;
    setOptions(undefined);
    resolve?.(accepted);
  }, []);
  useEffect(() => () => {
    pending.current?.(false);
    pending.current = undefined;
  }, []);

  return { requestConfirm, confirmation: options && <ConfirmationLayer options={options} finish={finish} /> };
}
