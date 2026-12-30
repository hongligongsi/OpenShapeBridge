// cnc_rules.go 负责把 OCCT 导出的「面级几何事实」组合成可判定的制造特征：
//   - 孔（整圈凹圆柱面聚合）、内圆角 / 底部 R 角（圆环与局部凹圆柱面）
//   - 槽（平行相对凹平面）、薄壁（平行相对凸平面 / 同心薄壁圆筒）
//   - 疑似螺纹 / Logo / 倒扣特征（启发式，结果中如实标注局限）
//
// 这里只做几何推导，不产生 CNCIssue、不判风险等级；规则与文案集中在 cnc.go，
// 以便规则调整时无需改动特征算法。

package engine

import (
	"math"
	"sort"
)

// cncHoleFeature 是一处由同轴同径凹圆柱面聚合而成的孔。
type cncHoleFeature struct {
	Dir      [3]float64 // 轴向单位向量（符号已规范化）
	Origin   [3]float64 // 轴线参考点
	Radius   float64    // 半径（mm）
	TMin     float64    // 沿 Dir 相对 Origin 的起始位置（mm）
	TMax     float64    // 沿 Dir 相对 Origin 的结束位置（mm）
	Center   [3]float64 // 孔轴向中点
	Height   float64    // 孔深（mm）
	Buried   bool       // 沿轴向两端都不通向外形边界（埋入孔 / 侧向开口）
	Undercut bool       // 同轴存在局部扩径（阶梯孔 / 倒扣槽）
}

// cncFilletFeature 是一处凹圆角底面（内圆角或底部 R 角）。
type cncFilletFeature struct {
	Radius   float64
	Center   [3]float64
	Axis     [3]float64
	IsBottom bool
	Area     float64
}

// cncSlotFeature 是一对平行相对凹壁构成的槽。
type cncSlotFeature struct {
	Width    float64 // 槽宽（两壁间距，mm）
	Depth    float64 // 沿 Z 的槽深（mm）
	Length   float64 // 槽内另一切向长度（mm）
	Center   [3]float64
	Normal   [3]float64 // 宽度方向（壁面法向）
	Vertical bool       // 壁面是否竖直（沿 Z 加工）
}

// cncWallFeature 是一处薄壁候选（两相对外表面之间的材料厚度）。
type cncWallFeature struct {
	Thickness float64
	Center    [3]float64
	Normal    [3]float64
}

// cncRidgeFeature 是疑似螺纹的周期性牙型 ridges 聚合。
type cncRidgeFeature struct {
	Center   [3]float64
	Diameter float64
	Depth    float64
	Pitch    float64
	Ridges   int
}

// cncLogoFeature 是疑似 Logo / 文字 / 雕刻的浅小自由曲面区域（启发式）。
type cncLogoFeature struct {
	Center  [3]float64
	Size    [3]float64
	Area    float64
	Patches int
}

// cncUndercutFeature 是朝下凹面聚合成的倒扣区域（相对 +Z 退刀方向）。
type cncUndercutFeature struct {
	Center [3]float64
	Size   [3]float64
	Faces  int
}

// cncFaceCenter 返回面包围盒中心。
func cncFaceCenter(f CNCFace) [3]float64 {
	return [3]float64{
		(f.BMin[0] + f.BMax[0]) / 2,
		(f.BMin[1] + f.BMax[1]) / 2,
		(f.BMin[2] + f.BMax[2]) / 2,
	}
}

// cncFaceSize 返回面包围盒三向跨度。
func cncFaceSize(f CNCFace) [3]float64 {
	return [3]float64{
		f.BMax[0] - f.BMin[0],
		f.BMax[1] - f.BMin[1],
		f.BMax[2] - f.BMin[2],
	}
}

// cncCanonicalDir 把轴向量符号规范化（首个非零分量为正），便于同轴合并。
func cncCanonicalDir(d [3]float64) [3]float64 {
	n := normalize3(d)
	for k := 0; k < 3; k++ {
		if math.Abs(n[k]) > 1e-9 {
			if n[k] < 0 {
				return [3]float64{-n[0], -n[1], -n[2]}
			}
			break
		}
	}
	return n
}

// cncBoxSpanAlong 返回整个零件包围盒在给定轴向上的投影区间 [tMin, tMax]。
func cncBoxSpanAlong(min, max, origin, dir [3]float64) (float64, float64) {
	lo, hi := math.Inf(1), math.Inf(-1)
	for ix := 0; ix < 2; ix++ {
		for iy := 0; iy < 2; iy++ {
			for iz := 0; iz < 2; iz++ {
				p := [3]float64{
					[2]float64{min[0], max[0]}[ix],
					[2]float64{min[1], max[1]}[iy],
					[2]float64{min[2], max[2]}[iz],
				}
				t := dot3(sub3(p, origin), dir)
				if t < lo {
					lo = t
				}
				if t > hi {
					hi = t
				}
			}
		}
	}
	return lo, hi
}

// deriveCNCHoles 聚合整圈凹圆柱面为孔，并判断埋入孔 / 倒扣阶梯孔。
// uSpan > 5.0 rad（≈286°）视为整圈孔壁；局部圆弧凹圆柱面留给内圆角检测。
func deriveCNCHoles(faces []CNCFace, min, max [3]float64) []cncHoleFeature {
	const cosTol = 0.99985 // 约 1°
	holes := make([]cncHoleFeature, 0, 32)
	for _, f := range faces {
		if f.Type != CNCFaceCylinder || !f.Concave || f.Radius <= 1e-6 || f.VSpan <= 0.2 || f.USpan <= 5.0 {
			continue
		}
		dir := cncCanonicalDir(f.Normal)
		center := cncFaceCenter(f)
		// 轴向中点：面中心到轴线参考点的投影；高度取圆柱参数 v 跨度（比包围盒投影更精确）。
		t := dot3(sub3(center, f.Origin), dir)
		tMin, tMax := t-f.VSpan/2, t+f.VSpan/2
		matched := false
		for i := range holes {
			h := &holes[i]
			if math.Abs(dot3(dir, h.Dir)) < cosTol || math.Abs(f.Radius-h.Radius) > 0.05 {
				continue
			}
			w := sub3(f.Origin, h.Origin)
			along := dot3(w, h.Dir)
			perp := sub3(w, [3]float64{h.Dir[0] * along, h.Dir[1] * along, h.Dir[2] * along})
			if math.Hypot(math.Hypot(perp[0], perp[1]), perp[2]) > 0.2 {
				continue
			}
			if tMin < h.TMin {
				h.TMin = tMin
			}
			if tMax > h.TMax {
				h.TMax = tMax
			}
			matched = true
			break
		}
		if !matched {
			holes = append(holes, cncHoleFeature{
				Dir: dir, Origin: f.Origin, Radius: f.Radius, TMin: tMin, TMax: tMax,
			})
		}
	}
	for i := range holes {
		h := &holes[i]
		h.Height = math.Max(0, h.TMax-h.TMin)
		h.Center = [3]float64{
			h.Origin[0] + h.Dir[0]*(h.TMin+h.TMax)/2,
			h.Origin[1] + h.Dir[1]*(h.TMin+h.TMax)/2,
			h.Origin[2] + h.Dir[2]*(h.TMin+h.TMax)/2,
		}
		// 埋入孔：沿孔轴两端都不接近零件外表面（例如封闭孔腔或仅侧向开口）。
		boxLo, boxHi := cncBoxSpanAlong(min, max, h.Origin, h.Dir)
		h.Buried = h.TMin > boxLo+1.0 && h.TMax < boxHi-1.0
		// 倒扣阶梯孔：同轴附近存在半径明显更大（≥ 0.15 mm）的凹圆柱面且轴向重叠。
		for _, f := range faces {
			if f.Type != CNCFaceCylinder || !f.Concave || f.Radius <= h.Radius+0.15 {
				continue
			}
			if math.Abs(dot3(cncCanonicalDir(f.Normal), h.Dir)) < cosTol {
				continue
			}
			w := sub3(f.Origin, h.Origin)
			along := dot3(w, h.Dir)
			perp := sub3(w, [3]float64{h.Dir[0] * along, h.Dir[1] * along, h.Dir[2] * along})
			if math.Hypot(math.Hypot(perp[0], perp[1]), perp[2]) > 0.3 {
				continue
			}
			fc := cncFaceCenter(f)
			ft := dot3(sub3(fc, h.Origin), h.Dir)
			fLo, fHi := ft-f.VSpan/2, ft+f.VSpan/2
			if fLo < h.TMax-0.1 && fHi > h.TMin+0.1 {
				h.Undercut = true
				break
			}
		}
	}
	return holes
}

// cncFloorZLevels 收集水平（|n.z| > 0.95）平面的 Z 高度，用于判定「底面 R 角」。
func cncFloorZLevels(faces []CNCFace) []float64 {
	levels := make([]float64, 0, 16)
	for _, f := range faces {
		if f.Type != CNCFacePlane || math.Abs(f.Normal[2]) < 0.95 || f.Area < 4 {
			continue
		}
		z := cncFaceCenter(f)[2]
		dup := false
		for _, old := range levels {
			if math.Abs(old-z) < 0.3 {
				dup = true
				break
			}
		}
		if !dup {
			levels = append(levels, z)
		}
	}
	return levels
}

// deriveCNCFillets 从凹圆环面与局部凹圆柱面推导内圆角 / 底部 R 角。
func deriveCNCFillets(faces []CNCFace, minZ float64) []cncFilletFeature {
	floors := cncFloorZLevels(faces)
	fillets := make([]cncFilletFeature, 0, 32)
	add := func(r float64, center, axis [3]float64, size [3]float64, bminZ, area float64) {
		if r <= 0.05 || r > 50 {
			return
		}
		// 底部 R：贴近零件最底面或某个水平槽/腔底面，且 Z 向跨度与圆角半径同量级。
		isBottom := size[2] <= r*2.6+0.6 &&
			(math.Abs(size[2]-r) <= r*0.8+0.6) &&
			(math.Abs(bminZ-minZ) <= r*1.6+0.8 || nearAnyLevel(bminZ, floors, 0.8))
		for i := range fillets {
			old := &fillets[i]
			if math.Abs(old.Radius-r) < 0.1 && distPoint3(old.Center, center) < 0.6 && old.IsBottom == isBottom {
				return
			}
		}
		fillets = append(fillets, cncFilletFeature{Radius: r, Center: center, Axis: axis, IsBottom: isBottom, Area: area})
	}
	for _, f := range faces {
		if !f.Concave {
			continue
		}
		size := cncFaceSize(f)
		center := cncFaceCenter(f)
		if f.Type == CNCFaceTorus && f.MinorRadius > 0.05 {
			add(f.MinorRadius, center, cncCanonicalDir(f.Normal), size, f.BMin[2], f.Area)
		} else if f.Type == CNCFaceCylinder && f.USpan <= 5.0 && f.VSpan >= 0.2 {
			// 局部圆弧凹圆柱面：通常是沿直线棱的倒圆，半径即圆柱半径。
			add(f.Radius, center, cncCanonicalDir(f.Normal), size, f.BMin[2], f.Area)
		}
	}
	return fillets
}

func nearAnyLevel(z float64, levels []float64, tol float64) bool {
	for _, lv := range levels {
		if math.Abs(lv-z) <= tol {
			return true
		}
	}
	return false
}

// parallelPairInfo 判断两个平面是否为「平行相对且投影有足够重叠」的竖直壁面，
// 返回法向间距 sep、水平切向重叠 ovH 与 Z 向重叠 ovZ。
// 调用方已保证壁面近似竖直（|n.z| < 0.35），因此法向轴必为 X 或 Y，
// 另两个切向轴按升序排列时 Z 总是第二个。
func parallelPairInfo(a, b CNCFace, maxSep float64) (sep, ovH, ovZ float64, ok bool) {
	if a.Type != CNCFacePlane || b.Type != CNCFacePlane || a.Area < 2 || b.Area < 2 {
		return 0, 0, 0, false
	}
	na, nb := normalize3(a.Normal), normalize3(b.Normal)
	if dot3(na, nb) > -0.999 {
		return 0, 0, 0, false
	}
	sep = math.Abs(dot3(sub3(b.Origin, a.Origin), na))
	if sep <= 1e-4 || sep > maxSep {
		return 0, 0, 0, false
	}
	axis := 0
	if math.Abs(na[1]) > math.Abs(na[axis]) {
		axis = 1
	}
	var ov [2]float64
	ti := 0
	for k := 0; k < 3; k++ {
		if k == axis {
			continue
		}
		ov[ti] = math.Min(a.BMax[k], b.BMax[k]) - math.Max(a.BMin[k], b.BMin[k])
		if ov[ti] < 2.0 {
			return 0, 0, 0, false
		}
		ti++
	}
	return sep, ov[0], ov[1], true
}

// deriveCNCSlots / deriveCNCThinWalls 共用平行面配对：
// 槽 = 双面均凹（之间是空腔）；薄壁 = 至少一面凸（之间是材料）。
func deriveCNCParallelFeatures(faces []CNCFace) ([]cncSlotFeature, []cncWallFeature) {
	planes := make([]CNCFace, 0, len(faces))
	for _, f := range faces {
		if f.Type == CNCFacePlane && math.Abs(f.Normal[2]) < 0.35 {
			planes = append(planes, f)
		}
	}
	if len(planes) > 3000 {
		planes = planes[:3000]
	}
	slots := make([]cncSlotFeature, 0, 32)
	walls := make([]cncWallFeature, 0, 32)
	for i := 0; i < len(planes); i++ {
		for j := i + 1; j < len(planes); j++ {
			a, b := planes[i], planes[j]
			sep, ovH, ovZ, ok := parallelPairInfo(a, b, 30)
			if !ok {
				continue
			}
			// 竖直壁面的两个切向重叠中，第二个一定是 Z 向（见 parallelPairInfo 注释）。
			depth, length := ovZ, ovH
			na := normalize3(a.Normal)
			ca, cb := cncFaceCenter(a), cncFaceCenter(b)
			center := [3]float64{(ca[0] + cb[0]) / 2, (ca[1] + cb[1]) / 2, (ca[2] + cb[2]) / 2}
			if a.Concave && b.Concave {
				dup := false
				for _, s := range slots {
					if math.Abs(s.Width-sep) < 0.2 && distPoint3(s.Center, center) < 2.0 {
						dup = true
						break
					}
				}
				if !dup && len(slots) < 300 {
					slots = append(slots, cncSlotFeature{
						Width: sep, Depth: depth, Length: length,
						Center: center, Normal: na, Vertical: true,
					})
				}
			} else if !a.Concave || !b.Concave {
				if sep > 3.0 {
					continue
				}
				dup := false
				for _, w := range walls {
					if math.Abs(w.Thickness-sep) < 0.15 && distPoint3(w.Center, center) < 2.0 {
						dup = true
						break
					}
				}
				if !dup && len(walls) < 300 {
					walls = append(walls, cncWallFeature{Thickness: sep, Center: center, Normal: na})
				}
			}
		}
	}
	// 同心圆柱薄壁（管壁厚度 = |r2 - r1|）。
	const cosTol = 0.99985
	for i := 0; i < len(faces) && len(walls) < 300; i++ {
		a := faces[i]
		if a.Type != CNCFaceCylinder || a.Radius <= 1e-6 || a.VSpan < 1 {
			continue
		}
		for j := i + 1; j < len(faces); j++ {
			b := faces[j]
			if b.Type != CNCFaceCylinder || b.Radius <= 1e-6 || b.VSpan < 1 {
				continue
			}
			if math.Abs(dot3(cncCanonicalDir(a.Normal), cncCanonicalDir(b.Normal))) < cosTol {
				continue
			}
			w := sub3(b.Origin, a.Origin)
			along := dot3(w, cncCanonicalDir(a.Normal))
			perp := sub3(w, [3]float64{cncCanonicalDir(a.Normal)[0] * along, cncCanonicalDir(a.Normal)[1] * along, cncCanonicalDir(a.Normal)[2] * along})
			if math.Hypot(math.Hypot(perp[0], perp[1]), perp[2]) > 0.2 {
				continue
			}
			ca, cb := cncFaceCenter(a), cncFaceCenter(b)
			if math.Abs(ca[2]-cb[2]) > (a.VSpan+b.VSpan)/2 {
				continue
			}
			thick := math.Abs(a.Radius - b.Radius)
			if thick <= 0.05 || thick > 3.0 {
				continue
			}
			walls = append(walls, cncWallFeature{
				Thickness: thick,
				Center:    [3]float64{(ca[0] + cb[0]) / 2, (ca[1] + cb[1]) / 2, (ca[2] + cb[2]) / 2},
				Normal:    cncCanonicalDir(a.Normal),
			})
			break
		}
	}
	return slots, walls
}

// deriveCNCUndercuts 从「朝下的凹面」聚合倒扣特征（相对 +Z 方向的刀具无法直接下刀）。
// 排除整圈孔壁与圆角，避免与倒扣孔 / 内圆角重复报同一几何。
func deriveCNCUndercuts(faces []CNCFace) []cncUndercutFeature {
	type patch struct {
		center [3]float64
		area   float64
	}
	patches := make([]patch, 0, 32)
	for _, f := range faces {
		if !f.Concave || f.Normal[2] > -0.7 || f.Area < 2 {
			continue
		}
		// 整圈孔壁由「倒扣孔」规则单独判断；圆环圆角由内圆角规则判断。
		if (f.Type == CNCFaceCylinder && f.USpan > 5.0) || f.Type == CNCFaceTorus {
			continue
		}
		patches = append(patches, patch{center: cncFaceCenter(f), area: f.Area})
	}
	clusters := make([]cncUndercutFeature, 0, 16)
	for _, p := range patches {
		matched := false
		for i := range clusters {
			c := &clusters[i]
			if distPoint3(c.Center, p.center) < 10 {
				for k := 0; k < 3; k++ {
					c.Center[k] = (c.Center[k]*float64(c.Faces) + p.center[k]) / float64(c.Faces+1)
					c.Size[k] = math.Max(c.Size[k], math.Abs(p.center[k]-c.Center[k])*2+2)
				}
				c.Faces++
				matched = true
				break
			}
		}
		if !matched && len(clusters) < 32 {
			clusters = append(clusters, cncUndercutFeature{
				Center: p.center, Size: [3]float64{2, 2, 2}, Faces: 1,
			})
		}
	}
	return clusters
}

// deriveCNCThreads 启发式识别疑似螺纹：
//
//	A) 同轴孔附近出现 ≥4 个间距均匀（≤2.5 mm）的小幅变径凹面（STEP 简化螺纹常用环带近似）；
//	B) 孔壁附近出现 ≥4 个轴向跨度小（≤2.5 mm）的自由曲面牙型碎片（螺旋面近似）。
//
// 由于 STEP 标准常把螺纹简化为光滑圆柱或近似曲面，结果必须标注「启发式识别，需人工复核」。
func deriveCNCThreads(faces []CNCFace, holes []cncHoleFeature) []cncRidgeFeature {
	out := make([]cncRidgeFeature, 0, 8)
	const cosTol = 0.999
	for _, h := range holes {
		zs := make([]float64, 0, 16)
		for _, f := range faces {
			if !f.Concave {
				continue
			}
			isRidge := (f.Type == CNCFaceCylinder || f.Type == CNCFaceCone || f.Type == CNCFaceTorus ||
				(f.Type == CNCFaceOther && cncFaceSize(f)[2] <= 2.5))
			if !isRidge {
				continue
			}
			r := f.Radius
			if f.Type == CNCFaceTorus {
				r = f.Radius + f.MinorRadius
			}
			if math.Abs(r-h.Radius) > 0.7 {
				continue
			}
			dir := cncCanonicalDir(f.Normal)
			if math.Abs(dot3(dir, h.Dir)) < cosTol {
				continue
			}
			w := sub3(cncFaceCenter(f), h.Origin)
			along := dot3(w, h.Dir)
			perp := sub3(w, [3]float64{h.Dir[0] * along, h.Dir[1] * along, h.Dir[2] * along})
			if math.Hypot(math.Hypot(perp[0], perp[1]), perp[2]) > h.Radius*0.6+1.0 {
				continue
			}
			if along >= h.TMin-0.5 && along <= h.TMax+0.5 {
				zs = append(zs, along)
			}
		}
		if len(zs) < 4 {
			continue
		}
		sort.Float64s(zs)
		pitches := make([]float64, 0, len(zs)-1)
		for i := 1; i < len(zs); i++ {
			d := zs[i] - zs[i-1]
			if d > 0.15 && d <= 3.0 {
				pitches = append(pitches, d)
			}
		}
		if len(pitches) < 3 {
			continue
		}
		mean := 0.0
		for _, p := range pitches {
			mean += p
		}
		mean /= float64(len(pitches))
		// 间距需大致均匀，避免把阶梯孔 / 多个相邻倒角误判为螺纹。
		dev := 0.0
		for _, p := range pitches {
			dev += math.Abs(p - mean)
		}
		dev /= float64(len(pitches))
		if mean <= 2.5 && dev <= mean*0.45 {
			out = append(out, cncRidgeFeature{
				Center: h.Center, Diameter: 2 * h.Radius, Depth: h.Height,
				Pitch: mean, Ridges: len(pitches) + 1,
			})
		}
	}
	return out
}

// deriveCNCLogos 启发式识别疑似 Logo / 文字 / 雕刻：
// 位于大平面上的浅小自由曲面（或密集微平面）碎片，深度 ≤ 1.2 mm。
// 返回候选簇，文案明确说明「启发式识别，需人工复核」。
func deriveCNCLogos(faces []CNCFace) []cncLogoFeature {
	type patch struct {
		center [3]float64
		size   [3]float64
		area   float64
	}
	patches := make([]patch, 0, 32)
	for _, f := range faces {
		size := cncFaceSize(f)
		thin := math.Min(size[0], math.Min(size[1], size[2]))
		if thin > 1.2 || f.Area < 1 || f.Area > 800 {
			continue
		}
		// 只考虑雕刻/浮雕类浅特征：自由曲面，或很小的平面刻字面。
		if f.Type != CNCFaceOther && !(f.Type == CNCFacePlane && f.Area < 60) {
			continue
		}
		if f.Concave && thin < 0.05 {
			continue
		}
		patches = append(patches, patch{center: cncFaceCenter(f), size: size, area: f.Area})
	}
	clusters := make([]cncLogoFeature, 0, 8)
	for _, p := range patches {
		matched := false
		for i := range clusters {
			c := &clusters[i]
			if distPoint3(c.Center, p.center) < 6 {
				for k := 0; k < 3; k++ {
					c.Center[k] = (c.Center[k]*float64(c.Patches) + p.center[k]) / float64(c.Patches+1)
					c.Size[k] = math.Max(c.Size[k], math.Abs(p.center[k]-c.Center[k])*2+p.size[k])
				}
				c.Area += p.area
				c.Patches++
				matched = true
				break
			}
		}
		if !matched && len(clusters) < 24 {
			clusters = append(clusters, cncLogoFeature{
				Center: p.center, Size: p.size, Area: p.area, Patches: 1,
			})
		}
	}
	// 单个极小碎片很可能是数值噪声；要求多碎片簇或一定面积的浅雕刻面。
	out := make([]cncLogoFeature, 0, len(clusters))
	for _, c := range clusters {
		if c.Patches >= 2 || c.Area >= 8 {
			out = append(out, c)
		}
	}
	return out
}

// distPoint3 返回两点欧氏距离。
func distPoint3(a, b [3]float64) float64 {
	d := sub3(a, b)
	return math.Hypot(math.Hypot(d[0], d[1]), d[2])
}
