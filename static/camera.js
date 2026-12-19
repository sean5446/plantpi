// Camera page: refresh the live still on a timer and play the stored frames
// back as a timelapse. No build step and no third-party code, like the rest of
// the browser assets here.
(function () {
  "use strict";

  var script = document.currentScript || document.querySelector('script[data-live-seconds]');
  var liveSeconds = Number(script && script.dataset.liveSeconds) || 5;

  // Live view: reload the <img> with a cache-busting query. The server throttles
  // captures, so asking more often than it allows would only queue requests.
  var live = document.getElementById("live");
  if (live) {
    setInterval(function () {
      if (document.hidden) return; // a background tab should not drive the camera
      live.src = "/camera/live.jpg?t=" + Date.now();
    }, liveSeconds * 1000);
  }

  var player = document.getElementById("player");
  var frameImg = document.getElementById("frame");
  var empty = document.getElementById("no-frames");
  if (!player || !frameImg) return;

  var frames = [];
  var index = 0;
  var timer = null;

  var scrub = document.getElementById("scrub");
  var playBtn = document.getElementById("play");
  var speed = document.getElementById("speed");
  var stamp = document.getElementById("stamp");

  function show(i) {
    if (!frames.length) return;
    index = Math.max(0, Math.min(frames.length - 1, i));
    var frame = frames[index];
    frameImg.src = "/camera/frames/" + encodeURIComponent(frame.name);
    scrub.value = String(index);
    stamp.textContent = new Date(frame.taken).toLocaleString() +
      " · " + (index + 1) + " / " + frames.length;
  }

  function stop() {
    if (timer) clearInterval(timer);
    timer = null;
    playBtn.textContent = "Play";
  }

  function play() {
    stop();
    var fps = Number(speed.value) || 6;
    timer = setInterval(function () {
      if (index >= frames.length - 1) {
        show(0);
        return;
      }
      show(index + 1);
    }, 1000 / fps);
    playBtn.textContent = "Pause";
  }

  playBtn.addEventListener("click", function () {
    if (timer) stop(); else play();
  });
  scrub.addEventListener("input", function () {
    stop();
    show(Number(scrub.value));
  });
  speed.addEventListener("change", function () {
    if (timer) play();
  });

  fetch("/camera/frames.json?limit=600")
    .then(function (response) { return response.json(); })
    .then(function (data) {
      frames = (data && data.frames) || [];
      if (!frames.length) {
        empty.textContent = "No timelapse frames yet.";
        return;
      }
      empty.hidden = true;
      player.hidden = false;
      scrub.max = String(frames.length - 1);
      show(frames.length - 1); // open on the most recent frame
    })
    .catch(function (err) {
      empty.textContent = "Could not load frames: " + err;
    });
})();

// While a timelapse render is running the page has nothing to show but a
// line of text, so it asks the server every few seconds and reloads once the
// film is ready. Polling only exists while #rendering is on the page, so a
// finished or idle page makes no requests at all.
(function pollTimelapse() {
  if (!document.getElementById('rendering')) return;
  const tick = async () => {
    try {
      const state = await (await fetch('/camera/timelapse.json', { cache: 'no-store' })).json();
      if (!state.rendering) {
        location.href = '/camera';
        return;
      }
    } catch {
      // A failed poll is not worth reporting: the next one is 3s away, and
      // the render carries on regardless of whether the page can see it.
    }
    setTimeout(tick, 3000);
  };
  setTimeout(tick, 3000);
})();
