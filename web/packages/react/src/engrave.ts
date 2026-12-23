/* One line, drawn round and round from whoever is present, swelling where the light falls.
   Claude Mellan engraved a face this way in 1649. Here it has colour, and moves while its owner works. */

/** How the light runs from the portrait to the box and round it: turns of the wave a pixel, and a second. The box's own edge goes by the same. */
const RUN = 0.021,
  PACE = 1.7
export const stream = (run: number, time: number) =>
  (0.5 + 0.5 * Math.sin(run * RUN - time * PACE)) ** 3

const VERTEX = "attribute vec2 a;void main(){gl_Position=vec4(a,0.,1.);}"
const FRAGMENT = `#extension GL_OES_standard_derivatives : enable
precision highp float;
uniform vec2 size, src; uniform vec3 ink, wash; uniform vec4 calm, more, box;
uniform vec4 folk[8]; uniform vec3 inks[8], washes[8];
uniform float several, dpr, time, seed, energy, reach, pitch, hole, oval, thick, fold, side, print, join, bend, fall, drift; uniform vec2 beats[6];
const float TAU = 6.2831853;
vec3 mod289(vec3 x){return x-floor(x/289.)*289.;} vec2 mod289(vec2 x){return x-floor(x/289.)*289.;} vec3 perm(vec3 x){return mod289((x*34.+1.)*x);}
float noise(vec2 v){
  const vec4 C=vec4(.211324865,.366025404,-.577350269,.024390244);
  vec2 i=floor(v+dot(v,C.yy)), x0=v-i+dot(i,C.xx), i1=x0.x>x0.y?vec2(1.,0.):vec2(0.,1.); vec4 x12=x0.xyxy+C.xxzz; x12.xy-=i1; i=mod289(i);
  vec3 p=perm(perm(i.y+vec3(0.,i1.y,1.))+i.x+vec3(0.,i1.x,1.)), m=max(.5-vec3(dot(x0,x0),dot(x12.xy,x12.xy),dot(x12.zw,x12.zw)),0.); m=m*m; m=m*m;
  vec3 x=2.*fract(p*C.www)-1., h=abs(x)-.5, a0=x-floor(x+.5); m*=1.79284291-.85373472*(a0*a0+h*h);
  return 130.*dot(m,vec3(a0.x*x0.x+h.x*x0.y,a0.yz*x12.xz+h.yz*x12.yw));
}
float folds(vec2 p){ return noise(p*.0024+seed+vec2(drift*.012,-fall))*.72+noise(p*.0056-seed*1.3+vec2(0.,drift*.017-fall*1.9))*.28; }
float norm(vec2 v, float n){ v=max(v,1e-3); return pow(pow(v.x,n)+pow(v.y,n),1./n); }
// from the edge of the box one writes in; its bends grow rounder further out
float beside(vec2 c){ vec2 q=abs(c)-box.zw+bend, o=max(q,0.); float s=min(max(q.x,q.y),0.)-bend, e=length(o)+s; return mix(norm(o,3.2)+s,e,smoothstep(4.,70.,e)); }
// how far light has run along the edge: from the middle of the top, both ways, to the middle of the foot
float along(vec2 c){ float w=box.z, t=box.w, x=min(abs(c.x),w); return t-abs(c.y)>w-abs(c.x)?w+c.y+t:c.y<0.?x:2.*(w+t)-x; }
float ring(float s, float age){ float u=(s-age*210.)/(24.+age*44.); return exp(-u*u)*exp(-age*1.3)*step(0.,age); }
void main(){
  vec2 css=vec2(gl_FragCoord.x,size.y-gl_FragCoord.y)/dpr, p=css-src, q=p*vec2(1.,oval); float r=length(q), bare=r-hole;
  vec2 from=normalize(p+.001); vec3 dye=ink, haze=wash;
  if(several>.5){ // the line goes round each of them, and further out round them all: nobody is its middle. Beside whom it runs, it has that one's colour
    float sum=0., all=0.; vec2 lit=vec2(0.); vec3 i3=vec3(0.), w3=vec3(0.); float here=1e4;
    for(int i=0;i<8;i++){ vec4 f=folk[i]; if(f.w>.001){
      vec2 v=css-f.xy; float l=length(v)-f.z, d=max(l,.5)+60.*(1.-f.w)/f.w, k=f.w*exp((bare-d)/26.);
      here=min(here,l); sum+=pow(d,-2.4); all+=k; lit+=k*normalize(v+.001); i3+=k*inks[i]; w3+=k*washes[i]; } }
    bare=here; r=hole+pow(sum,-1./2.4); from=normalize(lit+.0001); dye=i3/all; haze=w3/all;
  }
  float far=r, near=0., s=r-hole, run=r, loose=1., spill=0., shade=0.;
  if(join>0.){
    vec2 c=css-box.xy; s=max(beside(c),0.);
    // level with the portrait's edge near the portrait, with the box's edge near the box, round them both further out: its edge is the innermost turn
    far=mix(r, hole+pow(pow(max(r-hole,.5),-2.4)+pow(max(s,.5),-2.4),-1./2.4), join); near=join*exp(-s/30.);
    float edge=along(c); run=mix(r, box.y-box.w-src.y+edge+s*.5, join*exp(-s/60.));
    spill=near*exp(-edge/300.);                                    // what reaches the box thins as it runs down its sides
    shade=join*smoothstep(-box.w,box.w+60.,c.y)*(1.-smoothstep(-90.,150.,abs(c.x)-box.z)); // and the box casts a shadow
    loose=1.-join*(1.-smoothstep(4.,150.,s));
  }
  float h=folds(p), base=(far+h*fold*loose*smoothstep(hole*.8,hole*.8+260.,r))/pitch+join*(.5-hole/pitch), turn=1.-near, a=turn*atan(q.y,q.x)/TAU, b=turn*atan(-q.y,-q.x)/TAU;
  float g=max(min(fwidth(base-a),fwidth(base-b))*dpr,1e-4);        // turns per css pixel
  float off=abs(fract(base-a)-.5)/g;                              // css pixels to the middle of the line
  float slope=(folds(p+from*14.)-h)*2.2;             // the side of a fold that faces the source is lit
  float light=exp(-r/reach)*(1.-shade*.75)+spill*.42, wave=energy*pow(.5+.5*sin(run*.030-time*2.4),3.)*exp(-r/(reach*1.25));
  float stream=join*pow(.5+.5*sin(run*${RUN}-time*${PACE}+h*2.*loose),3.);
  float told=0.; for(int i=0;i<6;i++) told+=ring(beats[i].y>.5?s:r-hole,beats[i].x);
  wave+=min(told,1.1)*1.15*exp(-r/(reach*1.3))*(1.-shade);        // words go up to whom they are for, not down the page light*=1.+stream*.95-join*.22;
  float d=clamp(light*(.5-slope*.95)*thick+wave*.5,0.,.86)*smoothstep(0.,.10,light-.06+wave*.3);
  vec2 c=(css-calm.xy)/max(calm.zw*mix(vec2(1.),vec2(1.32,1.2),join),1.); float quiet=1.-exp(-dot(c,c)*dot(c,c)); // an engraver leaves the lettering a blank
  float lee=side>0.?1.-smoothstep(.0,.62,p.x/max(r,1.)):1.;       // beside a small portrait: a crescent, away from the words
  if(more.z>1.){ vec2 m=abs(css-more.xy)/more.zw; m*=m; quiet*=1.-exp(-dot(m,m)*.9); } // a second place, longer than high: its own shape
  d*=mix(1.,quiet,step(1.,calm.z))*lee*mix(1.,smoothstep(1.5,3.5,s),join);   // the innermost turn is the box's own edge, drawn there
  float w=.5*min(d/g,mix(99.,3.4,join)), aa=.55/dpr+.12, open=smoothstep(-.5,.5,bare-join);
  float line=smoothstep(w+aa,w-aa,off)*smoothstep(0.,.35,w)*open, glow=(exp(-r/(reach*.78))*.62*(1.-shade*.6)+wave*.16)*open*(1.-print)*mix(.25,1.,lee);
  float grit=(fract(sin(dot(gl_FragCoord.xy,vec2(12.9898,78.233)))*43758.5453)-.5)/255.; // so that the faint end of the glow shows no steps
  gl_FragColor=vec4(dye*line+haze*glow*(1.-line),line+glow*(1.-line))+grit*step(.002,glow);
}`

type Triple = readonly [number, number, number]
/** How many the line can go round. More than that still have their portraits, only not each a turn of their own. */
export const MOST = 8
/** one of several who are present: the middle and half the width of the portrait, and how far it has come on, 0 to 1 */
export interface One {
  x: number
  y: number
  hole: number
  on: number
  ink: Triple
  wash: Triple
}
export interface Frame {
  /** css pixels: the source, how far the light reaches, the pitch of the line, half the width of the source */
  x: number
  y: number
  reach: number
  pitch: number
  hole: number
  /** width over height of the source */
  oval: number
  thick: number
  fold: number
  seed: number
  time: number
  energy: number
  side: boolean
  print: boolean
  ink: Triple
  wash: Triple
  /** where more than one is present. `x`, `y` and `hole` are then those of the one in the middle, from whom the folds are measured. */
  folk?: readonly One[] | undefined
  /** words to go round: middle and half size */
  calm?: readonly [number, number, number, number] | undefined
  /** more words, further down */
  more?: readonly [number, number, number, number] | undefined
  /** the box one writes in, as `calm`, with the length of its bends; and how far the light has joined it, 0 to 1 */
  box?: readonly [number, number, number, number] | undefined
  bend: number
  join: number
  /** how far the folds have come down, and the seconds they have drifted: neither goes on while the light stands still */
  fall: number
  drift: number
  /** seconds since each push, and whether it came from the box (1) or from the portrait (0) */
  beats: readonly (readonly [number, number])[]
}

export function engrave(canvas: HTMLCanvasElement): { draw(f: Frame): void } | null {
  let gl: WebGLRenderingContext | null = null
  try {
    gl = canvas.getContext("webgl", { antialias: false })
  } catch {
    /* none here */
  }
  if (!gl || !gl.getExtension("OES_standard_derivatives")) return null
  const g = gl,
    wide = matchMedia("(color-gamut: p3)").matches && "drawingBufferColorSpace" in g
  if (wide) g.drawingBufferColorSpace = "display-p3"
  const program = g.createProgram()!
  for (const [type, text] of [
    [g.VERTEX_SHADER, VERTEX],
    [g.FRAGMENT_SHADER, FRAGMENT],
  ] as const) {
    const s = g.createShader(type)!
    g.shaderSource(s, text)
    g.compileShader(s)
    g.attachShader(program, s)
  }
  g.linkProgram(program)
  if (!g.getProgramParameter(program, g.LINK_STATUS)) return null
  g.useProgram(program)
  g.bindBuffer(g.ARRAY_BUFFER, g.createBuffer())
  g.bufferData(g.ARRAY_BUFFER, new Float32Array([-1, -1, 3, -1, -1, 3]), g.STATIC_DRAW)
  const a = g.getAttribLocation(program, "a")
  g.enableVertexAttribArray(a)
  g.vertexAttribPointer(a, 2, g.FLOAT, false, 0, 0)
  const places = new Map<string, WebGLUniformLocation | null>()
  const at = (n: string) => {
    if (!places.has(n)) places.set(n, g.getUniformLocation(program, n))
    return places.get(n)!
  }
  return {
    draw(f) {
      const dpr = Math.min(devicePixelRatio || 1, 2.5),
        W = Math.round(canvas.clientWidth * dpr),
        H = Math.round(canvas.clientHeight * dpr)
      if (!W || !H) return
      if (canvas.width !== W || canvas.height !== H) {
        canvas.width = W
        canvas.height = H
      }
      g.viewport(0, 0, W, H)
      g.uniform2f(at("size"), W, H)
      g.uniform2f(at("src"), f.x, f.y)
      for (const n of [
        "time",
        "seed",
        "energy",
        "pitch",
        "hole",
        "oval",
        "thick",
        "fold",
        "bend",
        "fall",
        "drift",
      ] as const)
        g.uniform1f(at(n), f[n])
      g.uniform1f(at("dpr"), dpr)
      g.uniform1f(at("reach"), Math.max(f.reach, 1))
      g.uniform1f(at("side"), +f.side)
      g.uniform1f(at("print"), +f.print)
      g.uniform3fv(at("ink"), colour(f.ink, wide))
      g.uniform3fv(at("wash"), colour(f.wash, wide))
      g.uniform4fv(at("calm"), f.calm ?? [0, 0, 0, 0])
      g.uniform4fv(at("more"), f.more ?? [0, 0, 0, 0])
      g.uniform4fv(at("box"), f.box ?? [0, 0, 1, 1])
      g.uniform1f(at("join"), f.box ? f.join : 0)
      const folk = f.folk?.slice(0, MOST) ?? [],
        each = (v: (o: One) => readonly number[], n: number) =>
          Array.from({ length: MOST }, (_, i) =>
            folk[i] ? v(folk[i]) : Array<number>(n).fill(0),
          ).flat()
      g.uniform1f(at("several"), +(folk.length > 0))
      if (folk.length) {
        g.uniform4fv(
          at("folk"),
          each((o) => [o.x, o.y, o.hole, o.on], 4),
        )
        g.uniform3fv(
          at("inks"),
          each((o) => colour(o.ink, wide), 3),
        )
        g.uniform3fv(
          at("washes"),
          each((o) => colour(o.wash, wide), 3),
        )
      }
      g.uniform2fv(at("beats"), Array.from({ length: 6 }, (_, i) => f.beats[i] ?? [-1, 0]).flat())
      g.drawArrays(g.TRIANGLES, 0, 3)
    },
  }
}

/** oklch as the screen's own three numbers, as vivid as it can show them */
export function colour([L, C, H]: Triple, wide = false): [number, number, number] {
  const at = (c: number): [number, number, number] => {
    const a = c * Math.cos((H * Math.PI) / 180),
      b = c * Math.sin((H * Math.PI) / 180)
    const l = (L + 0.3963377774 * a + 0.2158037573 * b) ** 3,
      m = (L - 0.1055613458 * a - 0.0638541728 * b) ** 3,
      s = (L - 0.0894841775 * a - 1.291485548 * b) ** 3
    return wide
      ? [
          3.1277689714 * l - 2.2571357625 * m + 0.1293667912 * s,
          -1.0910090184 * l + 2.4133317103 * m - 0.3223226918 * s,
          -0.0260108068 * l - 0.5080413317 * m + 1.5340521385 * s,
        ]
      : [
          4.0767416621 * l - 3.3077115913 * m + 0.2309699292 * s,
          -1.2684380046 * l + 2.6097574011 * m - 0.3413193965 * s,
          -0.0041960863 * l - 0.7034186147 * m + 1.707614701 * s,
        ]
  }
  let c = C,
    v = at(c)
  while (c > 0 && v.some((x) => x < -0.0005 || x > 1.0005)) {
    c = Math.max(0, c - 0.004)
    v = at(c)
  }
  return v.map((x) => {
    const y = Math.min(1, Math.max(0, x))
    return y <= 0.0031308 ? 12.92 * y : 1.055 * y ** (1 / 2.4) - 0.055
  }) as [number, number, number]
}

/** Every name folds the line in its own way, always the same. */
export function seedOf(name: string) {
  let n = 7
  for (const c of name) n = (n * 31 + c.codePointAt(0)!) % 9973
  return n / 499
}
