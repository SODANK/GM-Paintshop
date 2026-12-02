package main

// paintshopPy is the client half of the Paintshop: a client patch registered with
// character.RegisterModuleClientPatch and pushed at the character list like the embedded
// server/character/clientpatches/*.py. It is a Go raw string because an overlay maps only .go
// files, so the Python must never contain a backtick. Python 2.3 (Stackless): no decorators,
// generator expressions, `with`, conditional expressions, set(), sorted() or try/except/finally
// in one statement. Spaces, not tabs. _gm_paintshop() ends in `return 1`.
const paintshopPy = `
# ============================================================================
#  GuriMoon module patch: station Paintshop (modules/GM-Paintshop)
#
#  Restores the station service CCP cut.  The client still carries its
#  service bit (const.stationServicePaintshop), its LoadSvc_paintshop sounds,
#  15 paint shaders (graphics 671-685) and the faction livery models; the
#  server's "paintshop" service holds the paint jobs.
#
#  1) Station lobby: svc.station.GetStationServiceInfo lists a Paintshop
#     button; the lobby's own service-mask test shows it only at stations
#     whose operation has the bit.  SetupService draws the usual header and
#     hands _LoadSvc a PaintshopPanel.
#  2) PaintshopPanel: a livery list, primary (hull) and secondary (stripes)
#     paint swatches, the fees and Apply / Reset to stock / Revert; a second
#     column picks an emblem (a LayerShape) and its colour.  Choices preview
#     on the hangar ship; leaving without Apply puts the saved look back.
#  3) Hangar: ShowActiveShip loads the preview or saved livery and paints it.
#  4) Space: Ship.LoadModel loads the livery named by the slim item's "paint"
#     key, Ship.Assemble paints it, and OnSlimItemChange repaints a ship in
#     range whose paint changes (a new livery shows at its next model load).
#
#  Paint goes on by material name: primary on 'main' / 'Caldari_BaseMaterial'
#  / 'metal' (hull), secondary on 'paint' (stripes).  Each painted area's
#  shader is copied first so one ship's paint cannot bleed onto another.
#  Emblems swap the hull's logo texture (Minmatar_logo_01+dirt) for a
#  LayerShape cell; see "Emblems" below.
# ============================================================================

def _gm_paintshop():
    svc = Import('svc')
    _psStation = svc.station
    _psOrigInfo = _psStation.GetStationServiceInfo.im_func
    if _psOrigInfo.func_name == '_PSGetStationServiceInfo':
        return 0  # an earlier push in this client process

    _psOrigSetup = _psStation.SetupService.im_func
    _psOrigShow = _psStation.ShowActiveShip.im_func
    _psG = _psOrigShow.func_globals
    _psM = svc.medical.Initialize.im_func.func_globals
    uix = _psG['uix']
    xtriui = _psG['xtriui']
    blue = _psG['blue']
    trinity = _psG['trinity']
    uthread = _psG['uthread']
    log = _psG['log']
    nodemanager = _psG['nodemanager']
    util = _psM['util']
    listentry = _psM['listentry']
    spaceObject = Import('spaceObject')
    import sys
    import traceback

    _psBit = getattr(const, 'stationServicePaintshop', 131072)
    _psCatShip = getattr(const, 'categoryShip', 6)
    _psState = {'hangar': {}, 'preview': None, 'paintMats': {}, 'files': {}}

    # Service button and panel header art: icons34.dds slot 11, the 64px
    # "ship with a plus" icon.  The lobby maps service icons at scale 0.5 (a
    # 2x2 grid of 128px art), which cannot reach a 64px slot, so
    # _PSLoadServiceButtons maps this one button again at scale 0.25.
    _psIcon = '34_11'

    def _PSSend(text):
        try:
            eve.RemoteSvc('paintshop').ClientError(text)
        except:
            pass

    def _PSLogErr(what):
        # The client log only reaches a running logserver.exe, so the
        # traceback also goes to the server log (paintshop.ClientError).
        info = sys.exc_info()
        try:
            text = 'GuriMoon Paintshop: ' + what + '\n' + ''.join(traceback.format_exception(info[0], info[1], info[2]))
            uthread.new(_PSSend, text[-4000:])
        except:
            pass
        log.LogException(extraText='GuriMoon Paintshop: ' + what, toAlertSvc=0, toMsgWindow=0)

    # ------------------------------------------------------------------
    #  Painting a model.
    # ------------------------------------------------------------------
    def _PSPaintMat(gid):
        if not gid:
            return None
        cache = _psState['paintMats']
        if not cache.has_key(gid):
            m = None
            try:
                sh = eve.rot.GetInstance(cfg.evegraphics.Get(gid).url3D)
                m = sh.shaderMaterials[0]
            except:
                _PSLogErr('paint %s did not load' % gid)
            cache[gid] = m
        return cache[gid]

    def _PSCopyColour(dst, src):
        for attr in ('diffuse', 'ambient', 'emissive'):
            try:
                c = getattr(src, attr, None)
                if c is not None:
                    setattr(dst, attr, c.CopyTo())
            except:
                pass

    def _PSSkipArea(area):
        name = str(getattr(area, 'name', '') or '').lower()
        if name[:7] == 'locator' or name[:7] == 'booster':
            return 1
        if name.find('trail') >= 0 or name.find('turret') >= 0:
            return 1
        return 0

    # Ship shaders name their materials. 'main' (Caldari: 'Caldari_BaseMaterial';
    # the Avatar: 'metal') tints the hull texture; 'paint' tints the greyscale
    # stripe mask (CaldariShared/c_paint.dds has no colour of its own). Primary
    # paints the hull, secondary the stripes. Glass, signs and dirt stay.
    _psSlots = {'main': 1, 'caldari_basematerial': 1, 'metal': 1, 'paint': 2}

    def _PSSlot(mat):
        return _psSlots.get(str(getattr(mat, 'name', '') or '').lower(), 0)

    def _PSAreas(model):
        out = []
        if model is None:
            return out
        try:
            areas = model.Find('trinity.TriArea')
        except:
            areas = []
        for area in areas:
            if not _PSSkipArea(area):
                out.append(area)
        return out

    def _PSMatLists(area):
        out = []
        sh = getattr(area, 'shader', None)
        if sh is not None:
            ml = getattr(sh, 'shaderMaterials', None)
            if ml is not None:
                out.append(ml)
        ml = getattr(area, 'areaMaterials', None)
        if ml is not None:
            out.append(ml)
        return out

    def _PSAreaSlots(area):
        bits = 0
        for ml in _PSMatLists(area):
            for i in range(len(ml)):
                bits = bits | _PSSlot(ml[i])
        return bits

    def _PSHasPaintLayer(model):
        # Bit 1: the hull takes a primary paint. Bit 2: it has stripes.
        bits = 0
        for area in _PSAreas(model):
            try:
                bits = bits | _PSAreaSlots(area)
            except:
                pass
        return bits

    def _PSOwnMat(ml, i):
        # A copied shader may still share its materials with the original;
        # swap in a private copy where the list allows it.
        m = ml[i]
        try:
            c = m.CopyTo()
            ml[i] = c
            return ml[i]
        except:
            return m

    def _PSPaint(model, primaryID, secondaryID):
        src = {1: _PSPaintMat(primaryID), 2: _PSPaintMat(secondaryID)}
        if model is None or (src[1] is None and src[2] is None):
            return 0
        n = 0
        for area in _PSAreas(model):
            try:
                bits = _PSAreaSlots(area)
                if not ((bits & 1 and src[1] is not None) or (bits & 2 and src[2] is not None)):
                    continue
                sh = getattr(area, 'shader', None)
                if sh is not None:
                    area.shader = sh.CopyTo()
                for ml in _PSMatLists(area):
                    for i in range(len(ml)):
                        p = src.get(_PSSlot(ml[i]), None)
                        if p is not None:
                            _PSCopyColour(_PSOwnMat(ml, i), p)
                            n = n + 1
            except:
                _PSLogErr('painting area %s' % getattr(area, 'name', '?'))
        if n == 0:
            log.general.Log('GuriMoon Paintshop: model %s has no paint layer' % getattr(model, 'name', '?'))
        return n

    # ------------------------------------------------------------------
    #  Emblems.  CCP cut the Paintshop's "LayerShape" library (graphics
    #  415-577: cells of the LogoLib sheets, the shapes corp logos use).
    #  An emblem has up to three layers (shape, colour), drawn bottom first
    #  like a corporation logo.
    #
    #  Where it shows:
    #  - logo points: nodes named locator_logo* (67 of 122 stock hulls).
    #    Each gets one copy of the Arbitrator's logo plate per layer, named
    #    psEmblem<n>; a plate the hull already carries there is hidden.
    #  - hull logo areas: areas textured with the placeholder
    #    MinmatarShared/Minmatar_logo_01+dirt outside any logo point
    #    (Minmatar hulls).  These take layer 1 only: a TriModel's areas
    #    list is locked ("No appends allowed"), so no area can be added
    #    for the layers above.
    #  A layer swaps its area's texture for the shape's LogoLib cell
    #  (pixels, scaling, translation; 3D areas need textureTransformFlags
    #  COUNT2) and tints the area's materials.
    #
    #  Stacking.  The plates are separate objects, and the renderer picks
    #  their draw order itself: at one spot it ties and the layers swapped
    #  order from frame to frame (flicker).  So the stack must not depend on
    #  draw order.  Plate n sits _psLayerLift * n of the plate's size out
    #  along the plate's normal (logoShape.tri is a quad in XZ, normal +Y),
    #  and plates above the first write depth with an alpha test, so a
    #  transparent texel hides nothing.  The depth test then puts the top
    #  layer in front whatever the draw order.
    #
    #  The model tree is walked by hand (children and object), the way the
    #  stock hangar code finds locator_logo: Find('trinity.TriTransform')
    #  does not return the locators.
    # ------------------------------------------------------------------
    _psPlateSrc = 'res:/Model/Ship/Amarr/ac1/ac1.blue'
    _psLessEqual = 4  # D3DCMP_LESSEQUAL
    _psGreater = 5    # D3DCMP_GREATER
    _psAlphaRef = 16  # alpha test: drops only fully clear texels
    _psLayerLift = 0.01

    def _PSP(p, i):
        if p is not None and len(p) > i:
            return p[i]
        return None

    def _PSName(n):
        return str(getattr(n, 'name', '') or '')

    def _PSKids(n):
        kids = []
        try:
            ch = getattr(n, 'children', None)
            if ch is not None:
                for i in range(len(ch)):
                    kids.append(ch[i])
        except:
            pass
        try:
            o = getattr(n, 'object', None)
            if o is not None:
                kids.append(o)
        except:
            pass
        return kids

    def _PSWalk(root):
        # [(node, depth, underLogoPoint, emblemLayer)]: every node under root.
        # emblemLayer is the n of the psEmblem<n> plate a node sits in, or -1.
        out = []
        if root is None:
            return out
        stack = [(root, 0, 0, -1)]
        while stack and len(out) < 3000:
            (n, d, under, layer) = stack.pop()
            out.append((n, d, under, layer))
            if d > 24:
                continue
            nm = _PSName(n)
            if nm[:12].lower() == 'locator_logo':
                under = 1
            if nm[:8] == 'psEmblem' and nm[8:].isdigit():
                layer = int(nm[8:])
            kids = _PSKids(n)
            kids.reverse()
            for k in kids:
                stack.append((k, d + 1, under, layer))
        return out

    def _PSIsLogoTex(tex):
        px = str(getattr(tex, 'pixels', '') or '').lower()
        return px.find('minmatar_logo') >= 0 or px.find('/logolib') >= 0

    def _PSAreasOf(n):
        try:
            al = getattr(n, 'areas', None)
            if al is not None:
                return [al[i] for i in range(len(al))]
        except:
            pass
        return []

    def _PSLogoTexIdx(area):
        tl = getattr(area, 'areaTextures', None)
        if tl is None:
            return -1
        for i in range(len(tl)):
            if _PSIsLogoTex(tl[i]):
                return i
        return -1

    def _PSScan(model):
        # What the model offers an emblem: the locator_logo points, the hull
        # logo areas with the model holding each, and the plate payloads
        # already under logo points.
        info = {'points': [], 'hull': [], 'plates': []}
        for (n, d, under, layer) in _PSWalk(model):
            if layer >= 0:
                continue
            nm = _PSName(n)
            if nm[:12].lower() == 'locator_logo':
                info['points'].append(n)
            for a in _PSAreasOf(n):
                if _PSName(a)[:12] == 'psEmblemArea' or _PSLogoTexIdx(a) < 0:
                    continue
                if under:
                    info['plates'].append(a)
                else:
                    info['hull'].append((n, a))
        return info

    def _PSEmblemSpots(model):
        # (hull logo areas, logo points): where an emblem can show.
        info = _PSScan(model)
        return (len(info['hull']), len(info['points']))

    def _PSPlate():
        # The Arbitrator's logo point, plate and all: the template for the
        # plates fitted on logo points.
        if not _psState.has_key('plate'):
            plate = None
            try:
                src = eve.rot.GetCopy(_psPlateSrc)
                for t in _PSScan(src)['points']:
                    for (n, d, under, layer) in _PSWalk(t):
                        if [a for a in _PSAreasOf(n) if _PSLogoTexIdx(a) >= 0]:
                            plate = t
                            break
                    if plate is not None:
                        break
            except:
                _PSLogErr('emblem plate')
            if plate is None:
                _PSNote('emblem plate: no logo plate found in ' + _psPlateSrc)
            _psState['plate'] = plate
        return _psState['plate']

    def _PSShape(url):
        cache = _psState.setdefault('shapes', {})
        if not cache.has_key(url):
            s = None
            try:
                s = eve.rot.GetInstance(url)
            except:
                _PSLogErr('emblem %s did not load' % url)
            cache[url] = s
        return cache[url]

    def _PSOverlayShader(sh):
        # A layer above the first: writes depth (it sits in front of the
        # one below) but alpha tests, so its clear texels write nothing.
        try:
            sh.zFunc = _psLessEqual
            sh.writeZ = 1
        except:
            _PSLogErr('emblem overlay depth')
        seen = []
        for attr in ('passes', 'passes2Stage', 'passes3Stage', 'passes4Stage'):
            pl = getattr(sh, attr, None)
            if pl is None:
                continue
            try:
                for i in range(len(pl)):
                    p = pl[i]
                    if p in seen:
                        continue
                    seen.append(p)
                    p.alphaFunc = getattr(trinity, 'TRICMP_GREATER', _psGreater)
                    p.alphaRef = _psAlphaRef
            except:
                _PSLogErr('emblem overlay alpha test')

    def _PSLift(plate, k):
        # Moves layer k's plate k * _psLayerLift of its size out along its
        # normal: the logo transform's local +Y.  plate has no rotation or
        # scale of its own, so its translation is in the same space as the
        # logo transform's.
        if k <= 0:
            return
        tf = None
        for c in _PSKids(plate):
            if getattr(c, 'rotation', None) is None:
                continue
            for (m, d, under, layer) in _PSWalk(c):
                if [a for a in _PSAreasOf(m) if _PSLogoTexIdx(a) >= 0]:
                    tf = c
                    break
            if tf is not None:
                break
        if tf is None:
            return
        q = tf.rotation
        nx = 2.0 * (q.x * q.y - q.w * q.z)
        ny = 1.0 - 2.0 * (q.x * q.x + q.z * q.z)
        nz = 2.0 * (q.y * q.z + q.w * q.x)
        ln = (nx * nx + ny * ny + nz * nz) ** 0.5
        if ln <= 0.0:
            return
        s = tf.scaling
        size = max(abs(s.x), abs(s.z))
        lift = _psLayerLift * size * k / ln
        if k == 1:
            _psState['lift'] = '%.4f' % (lift * ln)
        plate.translation.SetXYZ(nx * lift, ny * lift, nz * lift)

    def _PSLayerArea(area, shape, col, overlay):
        # Puts one layer on area: its logo texture shows shape, tinted col.
        i = _PSLogoTexIdx(area)
        if i < 0:
            return 0
        tl = area.areaTextures
        try:
            c = tl[i].CopyTo()
            tl[i] = c
        except:
            pass
        t = tl[i]
        t.pixels = shape.pixels
        t.scaling.SetXYZ(shape.scaling.x, shape.scaling.y, 1.0)
        t.translation.SetXYZ(shape.translation.x, shape.translation.y, 0.0)
        t.textureTransformFlags = trinity.TRITTFF_COUNT2
        if col is not None or overlay:
            sh = getattr(area, 'shader', None)
            if sh is not None:
                area.shader = sh.CopyTo()
                if overlay:
                    _PSOverlayShader(area.shader)
            if col is not None:
                for ml in _PSMatLists(area):
                    for j in range(len(ml)):
                        _PSCopyColour(_PSOwnMat(ml, j), col)
        return 1

    def _PSClearEmblem(model):
        # Takes off what an earlier emblem added (plates, area copies).
        for (n, d, under, layer) in _PSWalk(model):
            try:
                ch = getattr(n, 'children', None)
                if ch is not None and _PSName(n)[:12].lower() == 'locator_logo':
                    for k in [ch[i] for i in range(len(ch))]:
                        if _PSName(k)[:8] == 'psEmblem':
                            ch.remove(k)
                al = getattr(n, 'areas', None)
                if al is not None:
                    for a in [al[i] for i in range(len(al))]:
                        if _PSName(a)[:12] == 'psEmblemArea':
                            al.remove(a)
            except:
                _PSLogErr('clearing emblem')

    def _PSEmblem(model, layers):
        # layers: ((shapeURL, colorID), ...), bottom first.  Returns how many
        # areas took a layer.
        if model is None:
            return 0
        _PSClearEmblem(model)
        want = []
        for l in layers or ():
            shape = _PSShape(_PSP(l, 0))
            if shape is not None:
                want.append((shape, _PSPaintMat(_PSP(l, 1))))
        if not want:
            return 0
        info = _PSScan(model)
        n = 0
        # Hull logo areas: layer 1 only (the areas list takes no appends).
        for (holder, area) in info['hull']:
            try:
                (shape, col) = want[0]
                n = n + _PSLayerArea(area, shape, col, 0)
            except:
                _PSLogErr('emblem on %s' % _PSName(area))
        # Logo points: hide any plate already there, fit one per layer.
        plate = None
        if info['points']:
            plate = _PSPlate()
        for t in info['points']:
            if plate is None:
                break
            try:
                o = getattr(t, 'object', None)
                if o is not None and [a for a in _PSAreasOf(o) if _PSLogoTexIdx(a) >= 0]:
                    t.object = None
                for k in _PSKids(t):
                    if _PSName(k)[:8] != 'psEmblem':
                        for (m, d, under, layer) in _PSWalk(k):
                            if [a for a in _PSAreasOf(m) if _PSLogoTexIdx(a) >= 0]:
                                k.display = 0
                                break
                for k in range(len(want)):
                    (shape, col) = want[k]
                    h = plate.CopyTo()
                    h.name = 'psEmblem%d' % k
                    h.translation.SetXYZ(0.0, 0.0, 0.0)
                    h.scaling.SetXYZ(1.0, 1.0, 1.0)
                    r = h.rotation
                    r.x = 0.0
                    r.y = 0.0
                    r.z = 0.0
                    r.w = 1.0
                    h.display = 1
                    try:
                        _PSLift(h, k)
                    except:
                        _PSLogErr('emblem layer %d lift' % (k + 1))
                    for (m, d, under, layer) in _PSWalk(h):
                        try:
                            m.display = 1
                        except:
                            pass
                        for a in _PSAreasOf(m):
                            n = n + _PSLayerArea(a, shape, col, k > 0)
                    t.children.append(h)
                t.display = 1
            except:
                _PSLogErr('emblem on %s' % _PSName(t))
        return n

    # ------------------------------------------------------------------
    #  Diagnostics: what the patch sees on a hull, sent to the server log
    #  (paintshop.ClientNote) once per model per session.
    # ------------------------------------------------------------------
    def _PSSendNote(text):
        try:
            eve.RemoteSvc('paintshop').ClientNote(text)
        except:
            pass

    def _PSNote(text):
        try:
            uthread.new(_PSSendNote, 'GuriMoon Paintshop: ' + text)
        except:
            pass

    def _PSDump(model, title):
        done = _psState.setdefault('dumped', {})
        if model is None or done.has_key(title):
            return
        done[title] = 1
        lines = [title]
        try:
            for (n, d, under, layer) in _PSWalk(model):
                if len(lines) > 220:
                    lines.append('...')
                    break
                line = '  ' * d + getattr(n, '__typename__', '?') + ' ' + _PSName(n)
                if hasattr(n, 'display'):
                    line = line + ' display=%s' % getattr(n, 'display', '?')
                lines.append(line)
                for a in _PSAreasOf(n):
                    tex = []
                    tl = getattr(a, 'areaTextures', None)
                    if tl is not None:
                        for i in range(len(tl)):
                            tex.append(str(getattr(tl[i], 'pixels', '') or '').split('/')[-1])
                    sh = getattr(a, 'shader', None)
                    lines.append('  ' * (d + 1) + 'area ' + _PSName(a) + ' tex=' + ','.join(tex) + ' shader=' + _PSName(sh))
        except:
            _PSLogErr('dump')
        _PSNote('\n'.join(lines))

    def _PSFileOK(path):
        files = _psState['files']
        if not files.has_key(path):
            ok = 0
            try:
                f = blue.ResFile()
                if f.Open(path):
                    ok = 1
                    f.Close()
            except:
                pass
            files[path] = ok
        return files[path]

    # ------------------------------------------------------------------
    #  1) Station service button and panel.
    # ------------------------------------------------------------------
    def _PSGetStationServiceInfo(self, _orig=_psOrigInfo, _bit=_psBit):
        _psState['station'] = self
        services = list(_orig(self))
        for s in services:
            if s[0] == 'paintshop':
                return services
        services.append(('paintshop', _psIcon, (_bit,), 1))
        return services

    def _PSHangarPaint(itemID):
        p = _psState['preview']
        if p is not None and p[0] == itemID:
            return p[1]
        cache = _psState['hangar']
        if not cache.has_key(itemID):
            got = None
            try:
                got = eve.RemoteSvc('paintshop').GetPaint([itemID]).get(itemID, None)
            except:
                _PSLogErr('GetPaint')
            cache[itemID] = got
        return cache[itemID]

    # eve.LocalSvc('station') is a call proxy (FastCallWrapper): methods work
    # through it, attributes such as activeShipItem do not.  The real service
    # object is remembered whenever one of its patched methods runs.
    def _PSStation():
        return _psState.get('station', None)

    def _PSRefreshHangarShip():
        st = _PSStation()
        if st is not None and getattr(st, 'activeShipItem', None) is not None:
            st.ShowActiveShip()

    class PaintshopPanel:
        def __init__(self):
            self.opts = None
            self.sel = ['', 0, 0, 0, 0, 0, 0, 0, 0]
            self.layer = 0  # the emblem layer the shape and colour grids edit
            self.busy = 0
            self.shipID = None
            self.par = None
            self.sr = util.KeyVal()

        def Initialize(self, panel):
            try:
                self.Open(panel)
            except:
                _PSLogErr('opening the panel')
                try:
                    uix.Flush(self.par)
                    uix.GetText('The Paintshop could not open; the error went to the server log.', self.par, left=0, top=4, width=420, autoHeight=1)
                except:
                    pass

        def Open(self, panel):
            self.shipID = eve.session.shipid
            self.par = uix.GetContainer('paintshop', align=uix.UI_ALCLIENT, where=panel, left=16, top=8)
            try:
                self.opts = eve.RemoteSvc('paintshop').GetOptions(self.shipID)
            except:
                self.opts = None
                _PSLogErr('GetOptions')
            if not self.opts or not self.opts['enabled']:
                reason = 'The Paintshop is not available.'
                if self.opts and self.opts['reason']:
                    reason = self.opts['reason']
                uix.GetText(reason, self.par, left=0, top=4, width=420, autoHeight=1)
                return
            self.sel = list(self.opts['current'])
            self.paintNames = {0: "Model's own"}
            for (gid, name, url) in self.opts['paints']:
                self.paintNames[gid] = name
            self.liveryNames = {'': 'Stock'}
            self.liveryURLs = {'': None}
            for (key, label, url) in self.opts['liveries']:
                self.liveryNames[key] = label
                self.liveryURLs[key] = url
            self.shapeURLs = {0: None}
            self.shapeNos = {}
            n = 0
            for (gid, url) in self.opts['shapes']:
                self.shapeURLs[gid] = url
                n = n + 1
                self.shapeNos[gid] = n
            self.Build()
            self.Refresh()

        def Build(self):
            # One compact column on the left; the ship stays in view.
            w = 300
            y = 0
            uix.GetText('LIVERY', self.par, left=0, top=y, autoWidth=1, autoHeight=1, fontsize=10, hspace=1)
            y = y + 14
            stockName = 'stock model'
            st = _PSStation()
            if st is not None and getattr(st, 'activeShipItem', None) is not None:
                stockName = cfg.invtypes.Get(st.activeShipItem.typeID).name
            rows = [listentry.Get('Generic', {'label': 'Stock (%s)' % stockName, 'psKey': '', 'OnClick': self.OnLivery, 'isSelected': self.sel[0] == ''})]
            for (key, label, url) in self.opts['liveries']:
                rows.append(listentry.Get('Generic', {'label': label, 'psKey': key, 'OnClick': self.OnLivery, 'isSelected': self.sel[0] == key}))
            # Fit the list to its rows, up to ten; longer lists scroll.
            lh = min(max(len(rows), 2), 10) * 19 + 4
            lp = uix.GetContainer('liveryscroll', align=uix.UI_ALNONE, where=self.par, left=0, top=y, width=w, height=lh)
            self.sr.liveries = xtriui.Scroll(lp)
            self.sr.liveries.Startup()
            self.sr.liveries.multiSelect = 0
            self.sr.liveries.Load(contentList=rows)
            y = y + lh + 12

            self.sr.primLabel = uix.GetText('PRIMARY (HULL)', self.par, left=0, top=y, autoWidth=1, autoHeight=1, fontsize=10, hspace=1)
            self.sr.secLabel = uix.GetText('SECONDARY (STRIPES)', self.par, left=160, top=y, autoWidth=1, autoHeight=1, fontsize=10, hspace=1)
            self.sr.prim = self.Swatches(0, y + 14, self.OnPrimary)
            self.sr.sec = self.Swatches(160, y + 14, self.OnSecondary)
            self.sr.noLayer = uix.GetText('This hull has no paint layer: liveries only.', self.par, left=0, top=y + 14, width=w, autoHeight=1)
            y = y + 14 + 132 + 12

            self.sr.lines = []
            for i in range(5):
                self.sr.lines.append(uix.GetText('', self.par, left=0, top=y + i * 16, width=w, autoHeight=1))
            y = y + 5 * 16 + 8
            b1 = uix.GetButton(self.par, 'Apply', size=81, left=0, top=y, func=self.Apply)
            b2 = uix.GetButton(self.par, 'Reset to stock', size=81, left=b1.width + 4, top=y, func=self.ResetToStock)
            uix.GetButton(self.par, 'Revert', size=81, left=b1.width + b2.width + 8, top=y, func=self.Revert)
            self.BuildEmblem(w + 24)

        def BuildEmblem(self, x):
            # The second column, in the space right of the paint column: three
            # layers like a corporation logo, each a shape and a colour.
            y = 0
            uix.GetText('EMBLEM (3 LAYERS, BOTTOM FIRST)', self.par, left=x, top=y, autoWidth=1, autoHeight=1, fontsize=10, hspace=1)
            y = y + 14
            self.sr.emButtons = uix.GetContainer('emblembuttons', align=uix.UI_ALNONE, where=self.par, left=x, top=y, width=280, height=20)
            bx = 0
            for i in range(3):
                b = uix.GetButton(self.sr.emButtons, 'Layer %d' % (i + 1), size=54, left=bx, top=0, func=self.OnLayer, args=(i,))
                bx = bx + b.width + 2
            uix.GetButton(self.sr.emButtons, 'Corp logo', size=60, left=bx + 4, top=0, func=self.OnCorpLogo)
            y = y + 22
            self.sr.emLayer = uix.GetText('', self.par, left=x, top=y, width=280, autoHeight=1)
            y = y + 18
            cont = uix.GetContainer('emblems', align=uix.UI_ALNONE, where=self.par, left=x, top=y, width=280, height=8 * 32 + 4)
            scroll = xtriui.Scroll(cont)
            scroll.Startup()
            grey = trinity.TriColor()
            grey.SetRGB(0.35, 0.35, 0.35, 1.0)
            icons = [('res:/UI/Icon/Mapped/icon09_14.blue', grey, 0, self.OnShape)]
            for (gid, url) in self.opts['shapes']:
                icons.append((url, trinity.TriColor(0.0, 0.0, 0.0, 0.0), gid, self.OnShape))
            rows = []
            i = 0
            while i < len(icons):
                rows.append(listentry.Get('Icons', {'icons': icons[i:i + 8]}))
                i = i + 8
            scroll.Load(32, rows)
            self.sr.shapes = cont
            y = y + 8 * 32 + 4 + 12
            self.sr.emColLabel = uix.GetText('EMBLEM COLOUR', self.par, left=x, top=y, autoWidth=1, autoHeight=1, fontsize=10, hspace=1)
            self.sr.emCol = self.Swatches(x, y + 14, self.OnEmblemColour)
            y = y + 14 + 132 + 8
            self.sr.emNote = uix.GetText('', self.par, left=x, top=y, width=280, autoHeight=1)
            self.sr.emNone = uix.GetText('This hull has no logo point or logo surface: no emblem.', self.par, left=x, top=14, width=280, autoHeight=1)

        def Swatches(self, left, top, func):
            cont = uix.GetContainer('swatches', align=uix.UI_ALNONE, where=self.par, left=left, top=top, width=140, height=132)
            scroll = xtriui.Scroll(cont)
            scroll.Startup()
            grey = trinity.TriColor()
            grey.SetRGB(0.35, 0.35, 0.35, 1.0)
            icons = [('res:/UI/Icon/Mapped/icon09_14.blue', grey, 0, func)]
            for (gid, name, url) in self.opts['paints']:
                col = None
                try:
                    col = eve.rot.GetCopy(url).shaderMaterials[0].diffuse
                except:
                    _PSLogErr('swatch %s' % gid)
                if col is not None:
                    icons.append(('res:/UI/Icon/Mapped/icon09_14.blue', col, gid, func))
            rows = []
            i = 0
            while i < len(icons):
                rows.append(listentry.Get('Icons', {'icons': icons[i:i + 4]}))
                i = i + 4
            scroll.Load(32, rows)
            return cont

        def Fee(self):
            (fl, fp, fs, fe) = self.opts['fees']
            cur = self.opts['current']
            fee = 0.0
            if self.sel[0] != cur[0] and self.sel[0] != '':
                fee = fee + fl
            if self.sel[1] != cur[1] and self.sel[1] != 0:
                fee = fee + fp
            if self.sel[2] != cur[2] and self.sel[2] != 0:
                fee = fee + fs
            if self.EmblemChanged():
                fee = fee + fe
            return fee

        def EmblemChanged(self):
            cur = self.opts['current']
            return list(self.sel[3:9]) != list(cur[3:9]) and self.EmblemLayers() != []

        def EmblemLayers(self):
            # [(shapeURL, colorID), ...] of the layers with a shape, bottom first.
            out = []
            for i in range(3):
                sid = self.sel[3 + 2 * i]
                if sid and self.shapeURLs.get(sid, None):
                    out.append((self.shapeURLs[sid], self.sel[4 + 2 * i]))
            return out

        def Refresh(self):
            if not getattr(self.sr, 'lines', None):
                return
            (fl, fp, fs, fe) = self.opts['fees']
            model = getattr(_PSStation(), 'activeshipmodel', None)
            layers = _PSHasPaintLayer(model)
            for c in (self.sr.prim, self.sr.primLabel):
                c.state = [uix.UI_HIDDEN, uix.UI_NORMAL][layers & 1 and 1 or 0]
            for c in (self.sr.sec, self.sr.secLabel):
                c.state = [uix.UI_HIDDEN, uix.UI_NORMAL][layers & 2 and 1 or 0]
            self.sr.noLayer.state = [uix.UI_NORMAL, uix.UI_HIDDEN][layers and 1 or 0]
            (areas, points) = _PSEmblemSpots(model)
            can = (areas or points) and 1 or 0
            for c in (self.sr.emButtons, self.sr.emLayer, self.sr.shapes, self.sr.emColLabel, self.sr.emCol, self.sr.emNote):
                c.state = [uix.UI_HIDDEN, uix.UI_NORMAL][can]
            self.sr.emNone.state = [uix.UI_NORMAL, uix.UI_HIDDEN][can]
            if points:
                self.sr.emNote.text = 'Shown on %d logo point(s) on this hull. Fitted plates are experimental: check size and facing. Removing an emblem is free.' % points
            else:
                self.sr.emNote.text = "Shown on this hull's logo surface. Removing an emblem is free."
            self.sr.emLayer.text = 'Editing layer %d: %s' % (self.layer + 1, self.LayerName(self.layer))
            cur = self.opts['current']
            def slot(name, value, changed, fee):
                if changed and fee > 0:
                    return '%s: %s  (+%s)' % (name, value, util.FmtISK(fee))
                return '%s: %s' % (name, value)
            lines = [
                slot('Livery', self.liveryNames.get(self.sel[0], self.sel[0]), self.sel[0] != cur[0] and self.sel[0] != '', fl),
                slot('Hull', self.paintNames.get(self.sel[1], '?'), self.sel[1] != cur[1] and self.sel[1] != 0, fp),
                slot('Stripes', self.paintNames.get(self.sel[2], '?'), self.sel[2] != cur[2] and self.sel[2] != 0, fs),
                slot('Emblem', self.EmblemName(), self.EmblemChanged(), fe),
                'Total: %s   (stock is free)' % util.FmtISK(self.Fee()),
            ]
            for i in range(len(lines)):
                self.sr.lines[i].text = lines[i]

        def LayerName(self, i):
            sid = self.sel[3 + 2 * i]
            if not sid:
                return 'empty'
            name = 'shape %s' % self.shapeNos.get(sid, sid)
            col = self.sel[4 + 2 * i]
            if col:
                name = name + ' in ' + self.paintNames.get(col, '?')
            return name

        def EmblemName(self):
            used = []
            for i in range(3):
                if self.sel[3 + 2 * i]:
                    used.append(str(self.shapeNos.get(self.sel[3 + 2 * i], self.sel[3 + 2 * i])))
            if not used:
                return 'none'
            return 'shape ' + ' + '.join(used)

        def Preview(self):
            if list(self.sel) == list(self.opts['current']):
                _psState['preview'] = None
            else:
                _psState['preview'] = (self.shipID, (self.liveryURLs.get(self.sel[0], None), self.sel[1], self.sel[2],
                                                     tuple(self.EmblemLayers())))
            try:
                _PSRefreshHangarShip()
            except:
                _PSLogErr('preview')
            self.Refresh()

        def OnLivery(self, entry, *args):
            try:
                self.sel[0] = entry.sr.node.psKey
                self.Preview()
            except:
                _PSLogErr('livery')

        def OnPrimary(self, sender, *args):
            try:
                self.sel[1] = sender.sr.identifier
                self.Preview()
            except:
                _PSLogErr('primary')

        def OnSecondary(self, sender, *args):
            try:
                self.sel[2] = sender.sr.identifier
                self.Preview()
            except:
                _PSLogErr('secondary')

        def OnShape(self, sender, *args):
            try:
                i = 3 + 2 * self.layer
                self.sel[i] = sender.sr.identifier
                if not self.sel[i]:
                    self.sel[i + 1] = 0
                self.Preview()
            except:
                _PSLogErr('emblem shape')

        def OnEmblemColour(self, sender, *args):
            try:
                i = 3 + 2 * self.layer
                if not self.sel[i]:
                    eve.Message('CustomInfo', {'info': 'Pick a shape for layer %d first.' % (self.layer + 1)})
                    return
                self.sel[i + 1] = sender.sr.identifier
                self.Preview()
            except:
                _PSLogErr('emblem colour')

        def OnLayer(self, i, *args):
            try:
                self.layer = i
                self.Refresh()
            except:
                _PSLogErr('emblem layer')

        def OnCorpLogo(self, *args):
            # The pilot's corporation logo: its three shapes and colours come
            # from the same library (corp.shape1-3, corp.color1-3).
            try:
                corp = eve.LocalSvc('corp').GetCorporation()
                got = 0
                for i in range(3):
                    sid = getattr(corp, 'shape%d' % (i + 1), None) or 0
                    col = getattr(corp, 'color%d' % (i + 1), None) or 0
                    if not self.shapeURLs.get(sid, None):
                        sid = 0
                    if not sid or not self.paintNames.has_key(col):
                        col = 0
                    self.sel[3 + 2 * i] = sid
                    self.sel[4 + 2 * i] = col
                    if sid:
                        got = 1
                if not got:
                    eve.Message('CustomInfo', {'info': 'Your corporation has no logo the Paintshop can copy.'})
                self.Preview()
            except:
                _PSLogErr('corp logo')

        def Revert(self, *args):
            self.sel = list(self.opts['current'])
            self.Preview()
            self.ReloadLiveries()

        def ReloadLiveries(self):
            try:
                for node in self.sr.liveries.GetNodes():
                    if getattr(node, 'psKey', None) == self.sel[0]:
                        self.sr.liveries.SelectNode(node)
                        break
            except:
                _PSLogErr('livery list')

        def Apply(self, *args):
            if self.busy or not self.opts:
                return
            if list(self.sel) == list(self.opts['current']):
                return
            fee = self.Fee()
            if fee > 0:
                msg = 'Paint this ship for %s?' % util.FmtISK(fee)
                fmt = [{'type': 'text', 'text': msg, 'frame': 1}]
                if uix.HybridWnd(fmt, 'Paintshop', 1, None, uix.OKCANCEL, None, 300, 110, icon=uix.QUESTION) is None:
                    return
            self.Send(0)

        def ResetToStock(self, *args):
            if self.busy or not self.opts:
                return
            if list(self.opts['current']) == ['', 0, 0, 0, 0, 0, 0, 0, 0] and list(self.sel) == ['', 0, 0, 0, 0, 0, 0, 0, 0]:
                return
            self.Send(1)

        def Send(self, reset):
            self.busy = 1
            try:
                if reset:
                    res = eve.RemoteSvc('paintshop').Reset(self.shipID)
                else:
                    res = apply(eve.RemoteSvc('paintshop').Apply, [self.shipID] + list(self.sel))
                cur = res['current']
                self.opts['current'] = cur
                self.sel = list(cur)
                _psState['hangar'][self.shipID] = res['paint']
                _psState['preview'] = None
                try:
                    _PSRefreshHangarShip()
                except:
                    _PSLogErr('refresh after apply')
                self.ReloadLiveries()
                self.Refresh()
            finally:
                self.busy = 0

        def Reset(self):
            # The service closed: put the saved look back if a preview is showing.
            try:
                if _psState['preview'] is not None:
                    _psState['preview'] = None
                    _PSRefreshHangarShip()
            except:
                _PSLogErr('closing')
            self.opts = None
            self.par = None
            self.sr = util.KeyVal()

    def _PSSetupService(self, wnd, servicename, _orig=_psOrigSetup, _panel=PaintshopPanel):
        _psState['station'] = self
        if servicename != 'paintshop':
            return _orig(self, wnd, servicename)
        _orig(self, wnd, servicename)  # the header, icon and close X
        try:
            wnd.sr.caption.text = 'Paintshop'
        except:
            pass
        # The header falls back to icon 09_14, a blank cell: point its two
        # copies (the icon and the faint big one behind it) at the button art.
        try:
            sprites = list(wnd.sr.svcparent.children)
            iconpar = uix.GetChild(wnd.sr.svcparent, 'iconpar')
            if iconpar is not None:
                sprites = sprites + list(iconpar.children)
            for sp in sprites:
                tex = getattr(sp, 'texture', None)
                if tex is not None and str(getattr(tex, 'pixels', '')).lower().endswith('icons09.dds'):
                    uix.MapSprite(_psIcon, sp)
        except:
            _PSLogErr('header icon')
        return (_panel(), 'service')

    # The lobby maps every service icon at scale 0.5 (128px art); map the
    # Paintshop button again at 0.25 so its 64px icon shows.
    _psLobby = Import('form').Lobby
    _psOrigButtons = _psLobby.LoadServiceButtons.im_func

    def _PSLoadServiceButtons(self, parent, _orig=_psOrigButtons):
        ret = _orig(self, parent)
        try:
            for btn in parent.children:
                if getattr(btn, 'name', None) == 'paintshop':
                    uix.MapSprite(_psIcon, btn.sr.icon, scaling=0.25)
                    btn.hint = 'Paintshop'
        except:
            _PSLogErr('service button icon')
        return ret

    # ------------------------------------------------------------------
    #  3) Hangar ship: ShowActiveShip with the preview or saved paint.
    # ------------------------------------------------------------------
    def _PSShow(self, thread):
        for each in eve.triapp.tridev.scene.models[:]:
            if each.name == str(self.activeShip):
                eve.triapp.tridev.scene.models.remove(each)
        invitem = self.activeShipItem
        typeinfo = cfg.invtypes.Get(invitem.typeID)
        modelPath = typeinfo.Graphic().url3D
        paint = _PSHangarPaint(invitem.itemID)
        newModel = None
        if paint and paint[0] and _PSFileOK(paint[0]):
            newModel = eve.rot.GetCopy(paint[0])
        if newModel is None:
            newModel = eve.rot.GetCopy(modelPath)
        newModel.name = str(invitem.itemID)
        self.activeShip = invitem.itemID
        for i in range(8):
            setattr(newModel, 'treshold' + str(i), 1e-06)
        newModel.treshold0 = 0.0003
        newModel.lodBy = 0
        newModel.activeLevel = 0
        newModel.scaling.Scale(0.25)
        for child in newModel.children:
            for each in child.children:
                if each.name[:12] == 'locator_logo':
                    each.display = 1
                if each.name[:15] == 'locator_booster':
                    each.display = 0
        rotate = settings.user.ui.Get('orbitstation', 0)
        if rotate:
            newModel.rotationCurve = eve.rot.GetCopy('res:/UI/Curves/hangarrotation.blue')
        newModel.useCurves = rotate
        self.activeshipmodel = newModel
        zoomto = 0.0
        (minx, maxx, miny, maxy, minz, maxz) = self.FindHierarchicalBoundingBox(newModel, 0)
        newModel.translation.y = -miny / 4.0 + 60.0
        newModel.translation.x = 0.0
        newModel.translation.z = 0.0
        _PSDump(newModel, 'hangar model %s' % ((paint and paint[0]) or modelPath))
        if paint:
            _PSPaint(newModel, paint[1], paint[2])
            if _PSP(paint, 3):
                n = _PSEmblem(newModel, _PSP(paint, 3))
                (hull, points) = _PSEmblemSpots(newModel)
                _PSNote('emblem on %s: %d layer(s), %d area(s) took a layer; %d hull logo area(s), %d logo point(s); layer lift %s'
                        % ((paint and paint[0]) or modelPath, len(_PSP(paint, 3)), n, hull, points, _psState.get('lift', '-')))
        self.FitHardpoints()
        eve.triapp.tridev.scene.models.append(newModel)
        eve.triapp.tridev.scene.camera.parent = newModel
        self.Zoom(zoomto, thread=thread)

    def _PSShowActiveShip(self, thread=1, _orig=_psOrigShow):
        _psState['station'] = self
        try:
            return _PSShow(self, thread)
        except:
            _PSLogErr('hangar ship')
        return _orig(self, thread)

    # ------------------------------------------------------------------
    #  4) Ships in space.
    # ------------------------------------------------------------------
    _psShip = spaceObject.Ship
    _psOrigLoad = _psShip.LoadModel.im_func
    _psOrigAssemble = _psShip.Assemble.im_func

    def _PSSlimPaint(itemID):
        try:
            slim = eve.LocalSvc('michelle').GetBallpark().GetInvItem(itemID)
            if slim is not None:
                return slim.paint
        except:
            pass
        return None

    class _PSListener:
        __notifyevents__ = ['OnSlimItemChange']

        def OnSlimItemChange(self, oldSlim, newSlim):
            try:
                if newSlim is None or getattr(newSlim, 'categoryID', None) != _psCatShip:
                    return
                old = None
                if oldSlim is not None:
                    old = oldSlim.paint
                new = newSlim.paint
                if old == new or not new:
                    return
                ball = eve.LocalSvc('michelle').GetBall(newSlim.itemID)
                model = getattr(ball, 'model', None)
                if model is not None:
                    _PSPaint(model, new[1], new[2])
                    if _PSP(new, 3) != _PSP(old, 3):
                        _PSEmblem(model, _PSP(new, 3))
            except:
                _PSLogErr('OnSlimItemChange')

    _psListener = _PSListener()
    sm.RegisterNotify(_psListener)  # held weakly: _PSLoadModel's default argument keeps it

    def _PSLoadModel(self, fileName=None, useInstance=False, _orig=_psOrigLoad, _keep=_psListener):
        if fileName is None:
            p = _PSSlimPaint(self.id)
            if p and p[0] and _PSFileOK(p[0]):
                fileName = p[0]
        return _orig(self, fileName, useInstance)

    def _PSAssemble(self, _orig=_psOrigAssemble):
        ret = _orig(self)
        try:
            p = _PSSlimPaint(self.id)
            if p and (p[1] or p[2]):
                _PSPaint(self.model, p[1], p[2])
            if p and _PSP(p, 3):
                _PSEmblem(self.model, _PSP(p, 3))
        except:
            _PSLogErr('Assemble')
        return ret

    _psStation.GetStationServiceInfo = _PSGetStationServiceInfo
    _psStation.SetupService = _PSSetupService
    _psStation.ShowActiveShip = _PSShowActiveShip
    _psLobby.LoadServiceButtons = _PSLoadServiceButtons
    _psShip.LoadModel = _PSLoadModel
    _psShip.Assemble = _PSAssemble
    return 1
`
