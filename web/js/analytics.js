// Draws analytics trends with uPlot: income vs expense bars per month with a net worth
// line on its own scale and right axis, and planned vs actual expense with its variance as IBCS draws them. Each
// figure.trend or figure.plan holds its series as JSON, see analytics.trendChart and
// analytics.planChart.
(() => {
  const halfMonth = 15 * 24 * 60 * 60;
  let charts = [];
  // phones get a lower chart with slimmer axes, which else take half its width
  const narrow = (width) => width < 500;
  const height = (width) => (narrow(width) ? 180 : 220);

  // Resolve Oat's light-dark() tokens through an element's computed color;
  // custom properties themselves still contain expressions unsuitable for canvas.
  function colors() {
    const probe = document.createElement('span');
    probe.hidden = true;
    document.body.append(probe);
    const palette = {};
    for (const name of ['success', 'danger', 'primary', 'border', 'muted-foreground', 'foreground', 'background']) {
      probe.style.color = `var(--${name})`;
      palette[name] = getComputedStyle(probe).color;
    }
    probe.remove();
    return palette;
  }

  function bars(color, align, full) {
    return {
      stroke: color,
      fill: color,
      width: 0,
      paths: uPlot.paths.bars({ size: [0.4, 40], align }),
      points: { show: false },
      value: (u, v) => (v == null ? '' : full.format(v)),
    };
  }

  function render() {
    charts.forEach((c) => c.destroy());
    charts = [];
    const figures = document.querySelectorAll('figure.trend, figure.plan');
    if (!figures.length) return;
    const palette = colors();
    figures.forEach((fig) => {
      // Figure attributes arrive with every htmx response, including after settings change.
      const locale = fig.dataset.locale || document.documentElement.lang || undefined;
      const compactFormat = new Intl.NumberFormat(locale, { notation: 'compact' });
      // Russian thousands are "тыс.": "т." leaves the plot more room
      const compact = (v) => compactFormat.format(v).replace('тыс.', 'т.');
      const full = new Intl.NumberFormat(locale, {
        maximumFractionDigits: fig.hasAttribute('data-minor-units') ? 2 : 0,
      });
      const d = JSON.parse(fig.querySelector('script').textContent);
      // translated series labels, see internal/ui/analytics/analytics.templ
      const label = fig.dataset;
      const plan = fig.classList.contains('plan');
      const networth = d.balance != null;
      // expense over the plan, null in a month without a plan
      const variance = plan ? d.actual.map((v, i) => (d.planned[i] ? v - d.planned[i] : null)) : null;
      const signed = new Intl.NumberFormat(locale, {
        maximumFractionDigits: fig.hasAttribute('data-minor-units') ? 2 : 0,
        signDisplay: 'exceptZero',
      });
      // plan and expense bars overlap with the plan shifted left, as IBCS draws them:
      // widths and offsets are parts of a month, so they scale with the chart
      const month = 2 * halfMonth;
      const barWidth = 0.45 * month;
      const shifted = (shift) => ({ unit: 1, values: (u) => u.data[0].map((t) => t - barWidth / 2 + shift * month) });
      const width = { unit: 1, values: () => [barWidth] };
      const axis = { stroke: palette['muted-foreground'], grid: { stroke: palette.border, width: 1 }, ticks: { show: false } };
      // With no cursor over the chart the legend shows the last (current) month.
      const current = (u) => { if (u.cursor.idx == null) u.setLegend({ idx: u.data[0].length - 1 }); };
      const small = narrow(fig.clientWidth);
      // an axis is as wide as its longest label, as in uPlot's axis autosize demo
      const size = (u, values, i, cycle) => {
        const a = u.axes[i];
        if (cycle > 1) return a._size;
        const longest = (values ?? []).reduce((acc, v) => (v.length > acc.length ? v : acc), '');
        u.ctx.font = a.font[0];
        return Math.ceil(a.ticks.size + a.gap + u.ctx.measureText(longest).width / devicePixelRatio);
      };
      const chart = new uPlot({
        width: fig.clientWidth,
        height: height(fig.clientWidth),
        cursor: { points: { show: false }, drag: { x: false, y: false } },
        hooks: {
          ready: [current],
          setCursor: [current],
          // the variance strip's zero line, which red bars rise from and green ones hang off:
          // drawn like a grid line so it anchors the strip without outweighing the bars
          ...(plan ? {
            draw: [(u) => {
              const w = Math.round(devicePixelRatio);
              const y = Math.round(u.valToPos(0, 'variance', true)) + (w % 2) / 2;
              u.ctx.save();
              u.ctx.strokeStyle = palette.border;
              u.ctx.lineWidth = w;
              u.ctx.beginPath();
              u.ctx.moveTo(u.bbox.left, y);
              u.ctx.lineTo(u.bbox.left + u.bbox.width, y);
              u.ctx.stroke();
              u.ctx.restore();
            }],
          } : {}),
        },
        // the net worth line has no fill: give every legend marker its series color, but
        // the hollow plan bar's
        legend: { markers: { fill: (u, i) => (plan && i === 1 ? palette.background : u.series[i].stroke(u, i)) } },
        scales: {
          x: { time: true, range: (u, min, max) => [min - halfMonth, max + halfMonth] },
          // bars start at zero, a raised baseline would exaggerate gaps; they keep to the
          // lower 70% of the plot, the variance strip takes the upper quarter
          ...(plan ? {
            y: { range: (u, min, max) => [0, max / 0.7] },
            variance: {
              range: (u, min, max) => {
                const m = Math.max(Math.abs(min ?? 0), Math.abs(max ?? 0)) || 1;
                return [-7 * m, m];
              },
            },
          } : {}),
        },
        axes: [
          { ...axis, grid: { show: false }, splits: (u) => (small ? u.data[0].filter((_, i, ts) => (ts.length - 1 - i) % 2 === 0) : u.data[0]), values: (u, ts) => ts.map((t) => new Date(t * 1000).toLocaleDateString(locale, { month: 'short', timeZone: 'UTC' })) },
          // the variance strip above the bars has no labels or grid of its own
          {
            ...axis,
            size,
            values: (u, vs) => vs.map(compact),
            ...(plan ? {
              splits: (u, i, min, max, incr) => {
                const vs = [];
                for (let v = 0; v <= max * 0.7; v += incr) vs.push(v);
                return vs;
              },
            } : {}),
          },
          // net worth dwarfs a month of income or expense: its own scale, no grid
          ...(networth ? [{ ...axis, scale: 'networth', side: 1, size, grid: { show: false }, values: (u, vs) => vs.map(compact) }] : []),
        ],
        // IBCS plan vs actual: a hollow grey plan bar behind a solid foreground expense bar, and
        // above them the variance, red over the plan and green under it
        series: plan
          ? [
            {},
            {
              label: label.labelPlanned || 'Plan',
              ...bars(palette['muted-foreground'], 0, full),
              fill: palette.background,
              width: 1,
              paths: uPlot.paths.bars({ disp: { x0: shifted(-0.08), size: width } }),
            },
            {
              label: label.labelActual || 'Expense',
              ...bars(palette.foreground, 0, full),
              paths: uPlot.paths.bars({ disp: { x0: shifted(0.08), size: width } }),
            },
            {
              label: label.labelVariance || 'Variance',
              ...bars(palette.danger, 0, full),
              scale: 'variance',
              value: (u, v) => (v == null ? '' : signed.format(v)),
              paths: uPlot.paths.bars({
                disp: {
                  x0: shifted(0.08),
                  size: width,
                  fill: { unit: 3, values: () => variance.map((v) => (v > 0 ? palette.danger : palette.success)) },
                },
              }),
            },
          ]
          : [
            {},
            { label: label.labelIncome || 'Income', ...bars(palette.success, -1, full) },
            { label: label.labelExpense || 'Expense', ...bars(palette.danger, 1, full) },
            ...(networth ? [{ label: label.labelBalance || 'Net worth', scale: 'networth', stroke: palette.primary, width: 2, points: { size: 5 }, value: (u, v) => (v == null ? '' : full.format(v)) }] : []),
          ],
      }, plan ? [d.months, d.planned.map((v) => v || null), d.actual, variance] : networth ? [d.months, d.income, d.expense, d.balance] : [d.months, d.income, d.expense], fig);
      // the x axis already names the months: drop the month row from the legend
      chart.root.querySelector('.u-legend .u-series')?.remove();
      charts.push(chart);
    });
  }

  // colors come from the stylesheet, which DOMContentLoaded does not wait for: a
  // fast load, as from the PWA cache, drew every series in the fallback text color
  window.addEventListener('load', render);
  // a swap without charts, such as a toast, keeps the drawn ones; those it removed
  // from the page are destroyed
  document.addEventListener('htmx:after:settle', (e) => {
    if (e.target.querySelector?.('figure.trend, figure.plan')) {
      render();
      return;
    }
    charts = charts.filter((c) => {
      if (!c.root.isConnected) c.destroy();
      return c.root.isConnected;
    });
  });
  // colors are read from CSS once per render: redraw when the OS theme flips
  matchMedia('(prefers-color-scheme: dark)').addEventListener('change', render);
  window.addEventListener('resize', () => {
    charts.forEach((c) => {
      const width = c.root.parentElement.clientWidth;
      c.setSize({ width, height: height(width) });
    });
  });
})();
