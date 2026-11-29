import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { ModalFrame } from '../../src/ModalFrame';

afterEach(cleanup);

function renderModal(onClose: () => void, children = <input aria-label="Folder name" autoFocus />) {
  return render(
    <ModalFrame icon="folder" eyebrow="Your library" title="New folder" description="Group sources." onClose={onClose}>
      {children}
    </ModalFrame>,
  );
}

describe('ModalFrame', () => {
  it('closes on Escape', () => {
    const onClose = vi.fn();
    renderModal(onClose);

    fireEvent.keyDown(screen.getByRole('textbox', { name: 'Folder name' }), { key: 'Escape' });

    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it('keeps the dialog open when an inner control already handled Escape', () => {
    const onClose = vi.fn();
    renderModal(onClose, <button onKeyDown={(event) => { if (event.key === 'Escape') event.preventDefault(); }}>Folder picker</button>);

    fireEvent.keyDown(screen.getByRole('button', { name: 'Folder picker' }), { key: 'Escape' });

    expect(onClose).not.toHaveBeenCalled();
  });

  it('keeps focus on an autofocused field and traps Tab inside the dialog', () => {
    renderModal(vi.fn());
    const field = screen.getByRole('textbox', { name: 'Folder name' });
    const close = document.querySelector<HTMLButtonElement>('.modal-close');

    expect(document.activeElement).toBe(field);
    fireEvent.keyDown(field, { key: 'Tab' });
    expect(document.activeElement).toBe(close);
  });

  it('keeps focus in the next dialog when one dialog replaces another', () => {
    const opener = document.createElement('button');
    document.body.append(opener);
    opener.focus();
    const { rerender } = render(
      <ModalFrame key="manage" icon="settings" eyebrow="Manage folders" title="Manage folders" description="" onClose={vi.fn()}>
        <button>Rename</button>
      </ModalFrame>,
    );
    rerender(
      <ModalFrame key="edit" icon="edit" eyebrow="Your library" title="Edit folder" description="" onClose={vi.fn()}>
        <input aria-label="Folder name" autoFocus />
      </ModalFrame>,
    );

    expect(document.activeElement).toBe(screen.getByRole('textbox', { name: 'Folder name' }));
    opener.remove();
  });
});
