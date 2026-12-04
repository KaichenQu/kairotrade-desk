// Touch devices: Enter inserts a newline (the send button sends) and nothing steals focus to open the keyboard.
export const coarsePointer = () =>window.matchMedia('(pointer: coarse)').matches;
