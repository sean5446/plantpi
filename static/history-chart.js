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

  function tickLabel(ms) {
    const date = new Date(Number(ms));
    switch (payload.range) {
      case '24h':
        return date.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' });
      case '7d':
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
        maxTicksLimit: 8,
        maxRotation: 0,
        minRotation: 0,
        autoSkip: true,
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
  if (payload.y_onoff) {
    scales.y.min = 0;
    scales.y.max = 1;
  }
  if (hasRightAxis) {
    scales.y1 = {
      position: 'right',
      title: payload.y1_unit ? { display: true, text: payload.y1_unit } : { display: false },
      grid: { drawOnChartArea: false },
    };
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
        legend: {
          labels: { usePointStyle: true, boxWidth: 8, boxHeight: 8 },
        },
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
