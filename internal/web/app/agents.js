// The Copy button of /agents: the prompt as the page shows it goes to the clipboard. Without a
// clipboard (a page over plain http) the text is selected for the person to copy.
const btn = document.getElementById("copy"), box = document.getElementById("prompt");
if (btn && box) {
  const label = btn.textContent;
  let back = 0;
  btn.addEventListener("click", async () => {
    let said = btn.dataset.done;
    try { await navigator.clipboard.writeText(box.textContent); }
    catch { getSelection().selectAllChildren(box); said = btn.dataset.failed; }
    btn.textContent = said;
    clearTimeout(back);
    back = setTimeout(() => { btn.textContent = label; }, 2400);
  });
}
