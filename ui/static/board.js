"use strict";
// Shows the wall in full screen. The board inside it keeps refreshing.
document.addEventListener("click", (event) => {
  const button = event.target.closest("[data-fullscreen]");
  if (!button) return;
  const wall = document.getElementById(button.dataset.fullscreen);
  if (wall && wall.requestFullscreen) wall.requestFullscreen().catch(() => {});
});