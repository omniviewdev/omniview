import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { useState } from 'react';
import { afterEach, expect, it, vi } from 'vitest';
import { CENTRED, type Crop } from './crop';
import { PictureChoice, PictureCrop } from './PictureCrop';

afterEach(cleanup);

const picture = Object.defineProperties(new Image(), {
  naturalWidth: { value: 400 },
  naturalHeight: { value: 200 },
});
const file = new File(['x'], 'other.png', { type: 'image/png' });

/** The stage of the editor: the choice of a picture, and the crop of the one that was chosen. */
function Stage({
  onCrop,
  onFile,
  fit = 'fill',
}: {
  readonly onCrop: (crop: Crop) => void;
  readonly onFile: (file: File) => void;
  readonly fit?: Crop['fit'];
}) {
  const [chosen, setChosen] = useState(true);
  const [turned, setTurned] = useState(false);
  return chosen ? (
    <PictureCrop
      locked={undefined}
      picture={picture}
      name={undefined}
      crop={{ ...CENTRED, fit, zoom: 2, x: 0.25 }}
      onCrop={onCrop}
      onFile={onFile}
      onRemove={() => {
        setTurned(true);
        setChosen(false);
      }}
      takesFocus={turned}
    />
  ) : (
    <PictureChoice locked={undefined} onFile={onFile} takesFocus={turned} />
  );
}

it('zooms with the wheel round the centre, and keeps the wheel from the sheet', () => {
  const onCrop = vi.fn();
  render(<Stage onCrop={onCrop} onFile={vi.fn()} />);
  const square = screen.getByRole('button', { name: 'Move the picture' });
  expect(fireEvent.wheel(square, { deltaY: -100 }), 'taken').toBe(false);
  const [closer] = onCrop.mock.lastCall as [Crop];
  expect(closer.zoom).toBeGreaterThan(2);
  expect(closer.x / closer.zoom).toBeCloseTo(0.25 / 2);
  fireEvent.wheel(square, { deltaY: 100 });
  expect((onCrop.mock.lastCall as [Crop])[0].zoom).toBeLessThan(2);
});

it('leaves the wheel alone where the whole picture is shown', () => {
  const onCrop = vi.fn();
  render(<Stage onCrop={onCrop} onFile={vi.fn()} fit="fit" />);
  expect(
    fireEvent.wheel(screen.getByRole('button', { name: 'Move the picture' }), { deltaY: -100 }),
  ).toBe(true);
  expect(onCrop).not.toHaveBeenCalled();
});

it('takes a picture that is dropped on the one there is', () => {
  const onFile = vi.fn();
  render(<Stage onCrop={vi.fn()} onFile={onFile} />);
  fireEvent.drop(screen.getByRole('button', { name: 'Move the picture' }), {
    dataTransfer: { files: [file] },
  });
  expect(onFile).toHaveBeenCalledExactlyOnceWith(file);
});

it('gives the focus to the choice of a picture when the one there was is removed', async () => {
  render(<Stage onCrop={vi.fn()} onFile={vi.fn()} />);
  await userEvent.setup().click(screen.getByRole('button', { name: 'Remove' }));
  expect(screen.getByRole('button', { name: 'Choose picture…' })).toHaveFocus();
});
