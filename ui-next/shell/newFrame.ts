declare const OMNIVIEW_NEW_FRAME: boolean | undefined;

/** The window's new frame (`frame/`), in a build made with `OMNIVIEW_NEW_FRAME=1`: of the releases, only those of the channel `feature-look`. Off, its code is not in the build. */
export const NEW_FRAME = typeof OMNIVIEW_NEW_FRAME !== 'undefined' && OMNIVIEW_NEW_FRAME;
