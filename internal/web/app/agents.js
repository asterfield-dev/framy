// The Copy button of /agents: the prompt as the page shows it goes to the clipboard. Without a
// clipboard (a page over plain http) the text is selected, and copied from the selection if the browser
// allows; if not, the person copies it.
const btn = document.getElementById("copy"), box = document.getElementById("prompt");
if (btn && box) {
  const label = btn.textContent;
  let back = 0;
  btn.addEventListener("click", async () => {
    let said = btn.dataset.done;
    try { await navigator.clipboard.writeText(box.textContent); }
    catch {
      // Selected for the person; copied from the selection where the browser lets a page do that.
      getSelection().selectAllChildren(box);
      let ok = false;
      try { ok = document.execCommand("copy"); } catch {}
      if (!ok) said = btn.dataset.failed;
    }
    btn.textContent = said;
    clearTimeout(back);
    back = setTimeout(() => { btn.textContent = label; }, 2400);
  });
}
