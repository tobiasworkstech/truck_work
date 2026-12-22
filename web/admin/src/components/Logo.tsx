interface LogoProps {
  variant?: 'primary' | 'light';
  height?: number;
  showWordmark?: boolean;
}

export function Logo({
  variant = 'primary',
  height = 32,
  showWordmark = true,
}: LogoProps) {
  // Primary: saturated cherry-red cab + cream trailer (works on dark and light bg).
  // Light:   muted palette tuned for white/light backgrounds (cream→silver, red kept for brand).
  const palette =
    variant === 'light'
      ? {
          trailer: '#ffffff',
          trailerStroke: '#37414d',
          ribs: '#cdd5df',
          cab: '#a40e26',
          cabStroke: '#37414d',
          window: '#7eb0d8',
          door: '#7a0a1f',
          chrome: '#b0b3b8',
          tire: '#37414d',
          hub: '#cdd5df',
          headlight: '#f5b700',
          placard: '#f0c419',
          placardStroke: '#37414d',
          check: '#198754',
          ground: 'rgba(0,0,0,0.25)',
          wordmark: '#16263a',
        }
      : {
          trailer: '#f5f1e8',
          trailerStroke: '#1a1a1a',
          ribs: '#c9c2af',
          cab: '#c8102e',
          cabStroke: '#1a1a1a',
          window: '#4a90c8',
          door: '#7a0a1f',
          chrome: '#b0b3b8',
          tire: '#1a1a1a',
          hub: '#b0b3b8',
          headlight: '#fbbf24',
          placard: '#f0c419',
          placardStroke: '#1a1a1a',
          check: '#198754',
          ground: 'currentColor',
          wordmark: 'currentColor',
        };

  const viewBoxWidth = showWordmark ? 460 : 240;

  return (
    <svg
      xmlns="http://www.w3.org/2000/svg"
      viewBox={`0 0 ${viewBoxWidth} 80`}
      height={height}
      role="img"
      aria-label="Truck Work"
      style={{ display: 'block' }}
    >
      <title>Truck Work</title>
      <rect
        x="86"
        y="20"
        width="98"
        height="36"
        rx="2"
        fill={palette.trailer}
        stroke={palette.trailerStroke}
        strokeWidth="2"
      />
      <g stroke={palette.ribs} strokeWidth="1.5">
        {[100, 114, 128, 142, 156, 170].map((x) => (
          <line key={x} x1={x} y1="22" x2={x} y2="54" />
        ))}
      </g>
      <g transform="translate(178,28)">
        <rect
          x="0"
          y="0"
          width="20"
          height="22"
          rx="1.5"
          fill={palette.placard}
          stroke={palette.placardStroke}
          strokeWidth="1.5"
        />
        <rect
          x="6"
          y="-3"
          width="8"
          height="4"
          rx="1"
          fill={palette.placardStroke}
        />
        <path
          d="M3 8 L6 11 L11 5"
          fill="none"
          stroke={palette.check}
          strokeWidth="2"
          strokeLinecap="round"
          strokeLinejoin="round"
        />
        <path
          d="M3 16 L6 19 L11 13"
          fill="none"
          stroke={palette.check}
          strokeWidth="2"
          strokeLinecap="round"
          strokeLinejoin="round"
        />
      </g>
      <path
        d="M30 56 L30 36 L46 36 L52 24 L78 24 L78 56 Z"
        fill={palette.cab}
        stroke={palette.cabStroke}
        strokeWidth="2"
        strokeLinejoin="round"
      />
      <path
        d="M52 26 L74 26 L74 36 L48 36 Z"
        fill={palette.window}
        stroke={palette.cabStroke}
        strokeWidth="1.5"
        strokeLinejoin="round"
      />
      <line
        x1="64"
        y1="36"
        x2="64"
        y2="56"
        stroke={palette.door}
        strokeWidth="1.5"
      />
      <rect x="30" y="42" width="6" height="10" fill={palette.cabStroke} />
      <rect
        x="28"
        y="52"
        width="10"
        height="4"
        fill={palette.chrome}
        stroke={palette.cabStroke}
        strokeWidth="1"
      />
      <circle
        cx="33"
        cy="40"
        r="2"
        fill={palette.headlight}
        stroke={palette.cabStroke}
        strokeWidth="0.75"
      />
      <rect
        x="74"
        y="14"
        width="3"
        height="12"
        fill={palette.chrome}
        stroke={palette.cabStroke}
        strokeWidth="1"
      />
      {[44, 108, 166].map((cx) => (
        <g key={cx}>
          <circle cx={cx} cy="62" r="9" fill={palette.tire} />
          <circle
            cx={cx}
            cy="62"
            r="3.5"
            fill={palette.hub}
            stroke={palette.cabStroke}
            strokeWidth="1"
          />
        </g>
      ))}
      <line
        x1="20"
        y1="71.5"
        x2="220"
        y2="71.5"
        stroke={palette.ground}
        strokeWidth="1"
        opacity="0.4"
      />
      {showWordmark && (
        <g transform="translate(238,0)" fill={palette.wordmark}>
          <text
            x="0"
            y="38"
            fontFamily="ui-sans-serif, system-ui, -apple-system, sans-serif"
            fontSize="22"
            fontWeight="800"
            letterSpacing="1.2"
          >
            TRUCK WORK
          </text>
          <text
            x="2"
            y="58"
            fontFamily="ui-sans-serif, system-ui, -apple-system, sans-serif"
            fontSize="11"
            fontWeight="500"
            letterSpacing="3"
            opacity="0.7"
          >
            DISPATCH · TICKETS
          </text>
        </g>
      )}
    </svg>
  );
}
