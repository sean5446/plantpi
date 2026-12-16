(function () {
  const canvas = document.getElementById('history-chart');
  const dataEl = document.getElementById('chart-data');
  if (!canvas || !dataEl || typeof Chart === 'undefined') {
    return;
  }

  let payload;
  try {
    payload = JSON.parse(dataEl.textContent);
  } catch (err) {
    return;
  }

  function fmtValue(value, series) {
    if (value === null || value === undefined) {
      return '—';
    }
    if (series.onoff) {
      return Number(value) >= 0.5 ? 'On' : 'Off';
    }
    return Number(value).toFixed(series.decimals === undefined ? 1 : series.decimals);
  }

  function unitSuffix(series) {
    if (series.onoff || !series.unit) {
      return '';
    }
    return series.unit === '%' ? '%' : ' ' + series.unit;
  }

  // A phone has room for about a third of the label a laptop does, so the
  // longer two-part formats are dropped rather than left to overlap.
  const narrow = window.innerWidth < 640;

  function tickLabel(ms) {
    const date = new Date(Number(ms));
    switch (payload.range) {
      case '24h':
        // "06:46 AM" is eight characters and four of them will not fit across
        // a phone, least of all with a y axis down each side. The hour alone
        // is enough to place a point on a day; the tooltip has the minute.
        if (narrow) {
          return date.toLocaleTimeString([], { hour: 'numeric' });
        }
        return date.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' });
      case '7d':
        if (narrow) {
          return date.toLocaleDateString([], { weekday: 'short' });
        }
        return date.toLocaleDateString([], { weekday: 'short' }) + ' ' +
          date.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' });
      case '30d':
      case '90d':
        return date.toLocaleDateString([], { month: 'short', day: 'numeric' });
      default:
        return date.toLocaleDateString([], { month: 'short', year: 'numeric' });
    }
  }

  const hasRightAxis = payload.series.some(function (series) {
    return series.axis === 'y1';
  });

  // Follow the page's light/dark text color instead of Chart.js's fixed grey.
  Chart.defaults.color = getComputedStyle(document.body).color;
  Chart.defaults.borderColor = 'rgba(136, 136, 136, 0.25)';

  const scales = {
    x: {
      ticks: {
        // Eight date labels run into each other on a phone, and a second y
        // axis takes another slice of the width that is left.
        maxTicksLimit: narrow ? (hasRightAxis ? 4 : 5) : 8,
        maxRotation: 0,
        minRotation: 0,
        autoSkip: true,
        // autoSkip alone lets labels sit flush against each other, which
        // reads as one run-on string. Demand a gap.
        autoSkipPadding: narrow ? 14 : 6,
        callback: function (value) {
          return tickLabel(this.getLabelForValue(value));
        },
      },
      grid: { display: false },
    },
    y: {
      position: 'left',
      title: payload.y_unit && !payload.y_onoff
        ? { display: true, text: payload.y_unit }
        : { display: false },
      ticks: payload.y_onoff
        ? { stepSize: 1, callback: function (value) { return Number(value) >= 0.5 ? 'On' : 'Off'; } }
        : {},
    },
  };
  // The server says what range each axis should be read against, so a still
  // room does not get drawn as a storm. These are suggestedMin/suggestedMax
  // rather than min/max on purpose: Chart.js widens an axis whose data runs
  // past them, so framing the chart can never hide a reading.
  function frame(scale, min, max) {
    if (typeof min === 'number') {
      scale.suggestedMin = min;
    }
    if (typeof max === 'number') {
      scale.suggestedMax = max;
    }
  }

  if (payload.y_onoff) {
    scales.y.min = 0;
    scales.y.max = 1;
  } else {
    frame(scales.y, payload.y_min, payload.y_max);
  }
  if (hasRightAxis) {
    scales.y1 = {
      position: 'right',
      title: payload.y1_unit ? { display: true, text: payload.y1_unit } : { display: false },
      grid: { drawOnChartArea: false },
    };
    frame(scales.y1, payload.y1_min, payload.y1_max);
  }

  new Chart(canvas, {
    type: 'line',
    data: {
      labels: payload.labels,
      datasets: payload.series.map(function (series) {
        return {
          label: series.label,
          data: series.data,
          borderColor: series.color,
          backgroundColor: series.color,
          yAxisID: series.axis || 'y',
          stepped: series.step ? true : false,
          spanGaps: false,
          pointRadius: 0,
          pointHoverRadius: 4,
          borderWidth: 2,
          tension: series.step ? 0 : 0.15,
          unit: series.unit,
          onoff: series.onoff,
          decimals: series.decimals,
        };
      }),
    },
    options: {
      responsive: true,
      maintainAspectRatio: false,
      animation: false,
      interaction: { mode: 'index', intersect: false },
      plugins: {
        // The server-rendered summary table below the chart already lists
        // every series with its color swatch, so a legend here says it twice.
        legend: { display: false },
        tooltip: {
          callbacks: {
            title: function (items) {
              return new Date(Number(items[0].label)).toLocaleString();
            },
            label: function (context) {
              const series = context.dataset;
              return series.label + ': ' + fmtValue(context.parsed.y, series) + unitSuffix(series);
            },
          },
        },
      },
      scales: scales,
    },
  });
})();
