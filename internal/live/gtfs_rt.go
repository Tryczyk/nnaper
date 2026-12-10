package live

import (
	"encoding/binary"
	"fmt"
	"math"
)

// Minimal, zero-dependency, spec-compliant GTFS-RT Protobuf wire decoder
// supporting FeedMessage -> FeedEntity -> VehiclePosition & TripUpdate.

type gtfsRTVehicle struct {
	EntityID     string
	TripID       string
	RouteID      string
	VehicleID    string
	VehicleLabel string
	Lat          float64
	Lon          float64
	Bearing      float64
	SpeedMS      float64
	Timestamp    int64
	StopID       string
}

type gtfsRTStopDelay struct {
	StopID       string
	StopSequence int32
	DelaySec     int32
	HasDelay     bool
}

type gtfsRTTripUpdate struct {
	TripID      string
	RouteID     string
	DelaySec    int32
	HasDelay    bool
	StopUpdates []gtfsRTStopDelay
}

type pbReader struct {
	b []byte
	i int
}

func (r *pbReader) eof() bool { return r.i >= len(r.b) }

func (r *pbReader) readVarint() (uint64, error) {
	var v uint64
	var shift uint
	for shift < 64 {
		if r.i >= len(r.b) {
			return 0, fmt.Errorf("unexpected EOF in varint")
		}
		c := r.b[r.i]
		r.i++
		v |= uint64(c&0x7f) << shift
		if c < 0x80 {
			return v, nil
		}
		shift += 7
	}
	return 0, fmt.Errorf("varint overflow")
}

func (r *pbReader) readBytes() ([]byte, error) {
	n, err := r.readVarint()
	if err != nil {
		return nil, err
	}
	if n > uint64(len(r.b)-r.i) {
		return nil, fmt.Errorf("length-delimited field exceeds buffer")
	}
	out := r.b[r.i : r.i+int(n)]
	r.i += int(n)
	return out, nil
}

func (r *pbReader) readFixed32() (uint32, error) {
	if r.i+4 > len(r.b) {
		return 0, fmt.Errorf("unexpected EOF in fixed32")
	}
	v := binary.LittleEndian.Uint32(r.b[r.i : r.i+4])
	r.i += 4
	return v, nil
}

func (r *pbReader) readFixed64() (uint64, error) {
	if r.i+8 > len(r.b) {
		return 0, fmt.Errorf("unexpected EOF in fixed64")
	}
	v := binary.LittleEndian.Uint64(r.b[r.i : r.i+8])
	r.i += 8
	return v, nil
}

func (r *pbReader) skipField(wireType uint64) error {
	switch wireType {
	case 0:
		_, err := r.readVarint()
		return err
	case 1:
		_, err := r.readFixed64()
		return err
	case 2:
		_, err := r.readBytes()
		return err
	case 5:
		_, err := r.readFixed32()
		return err
	default:
		return fmt.Errorf("unsupported protobuf wire type %d", wireType)
	}
}

func decodeGTFSRTFeed(data []byte) ([]gtfsRTVehicle, []gtfsRTTripUpdate, error) {
	r := &pbReader{b: data}
	var vehicles []gtfsRTVehicle
	var updates []gtfsRTTripUpdate

	for !r.eof() {
		tag, err := r.readVarint()
		if err != nil {
			return vehicles, updates, err
		}
		fieldNum := tag >> 3
		wireType := tag & 7
		if fieldNum == 2 && wireType == 2 {
			entityBytes, err := r.readBytes()
			if err != nil {
				return vehicles, updates, err
			}
			v, u, hasV, hasU := decodeGTFSRTEntity(entityBytes)
			if hasV {
				vehicles = append(vehicles, v)
			}
			if hasU {
				updates = append(updates, u)
			}
		} else {
			if err := r.skipField(wireType); err != nil {
				return vehicles, updates, err
			}
		}
	}
	return vehicles, updates, nil
}

func decodeGTFSRTEntity(data []byte) (gtfsRTVehicle, gtfsRTTripUpdate, bool, bool) {
	r := &pbReader{b: data}
	var (
		id   string
		veh  gtfsRTVehicle
		upd  gtfsRTTripUpdate
		hasV bool
		hasU bool
	)
	for !r.eof() {
		tag, err := r.readVarint()
		if err != nil {
			break
		}
		fieldNum := tag >> 3
		wireType := tag & 7
		switch {
		case fieldNum == 1 && wireType == 2:
			b, err := r.readBytes()
			if err == nil {
				id = string(b)
			}
		case fieldNum == 3 && wireType == 2:
			b, err := r.readBytes()
			if err == nil {
				upd = decodeTripUpdate(b)
				hasU = upd.TripID != ""
			}
		case fieldNum == 4 && wireType == 2:
			b, err := r.readBytes()
			if err == nil {
				veh = decodeVehiclePosition(b)
				hasV = validLonLat(veh.Lon, veh.Lat)
			}
		default:
			if err := r.skipField(wireType); err != nil {
				return veh, upd, hasV, hasU
			}
		}
	}
	veh.EntityID = id
	return veh, upd, hasV, hasU
}

func decodeTripDescriptor(data []byte) (tripID, routeID string) {
	r := &pbReader{b: data}
	for !r.eof() {
		tag, err := r.readVarint()
		if err != nil {
			break
		}
		fieldNum := tag >> 3
		wireType := tag & 7
		switch {
		case fieldNum == 1 && wireType == 2:
			if b, err := r.readBytes(); err == nil {
				tripID = string(b)
			}
		case fieldNum == 5 && wireType == 2:
			if b, err := r.readBytes(); err == nil {
				routeID = string(b)
			}
		default:
			if err := r.skipField(wireType); err != nil {
				return tripID, routeID
			}
		}
	}
	return tripID, routeID
}

func decodeVehicleDescriptor(data []byte) (id, label string) {
	r := &pbReader{b: data}
	for !r.eof() {
		tag, err := r.readVarint()
		if err != nil {
			break
		}
		fieldNum := tag >> 3
		wireType := tag & 7
		switch {
		case fieldNum == 1 && wireType == 2:
			if b, err := r.readBytes(); err == nil {
				id = string(b)
			}
		case fieldNum == 2 && wireType == 2:
			if b, err := r.readBytes(); err == nil {
				label = string(b)
			}
		default:
			if err := r.skipField(wireType); err != nil {
				return id, label
			}
		}
	}
	return id, label
}

func decodePosition(data []byte) (lat, lon, bearing, speed float64) {
	r := &pbReader{b: data}
	for !r.eof() {
		tag, err := r.readVarint()
		if err != nil {
			break
		}
		fieldNum := tag >> 3
		wireType := tag & 7
		if wireType == 5 {
			u32, err := r.readFixed32()
			if err != nil {
				break
			}
			f := float64(math.Float32frombits(u32))
			switch fieldNum {
			case 1:
				lat = f
			case 2:
				lon = f
			case 3:
				bearing = f
			case 5:
				speed = f
			}
		} else {
			if err := r.skipField(wireType); err != nil {
				break
			}
		}
	}
	return lat, lon, bearing, speed
}

func decodeVehiclePosition(data []byte) gtfsRTVehicle {
	r := &pbReader{b: data}
	var v gtfsRTVehicle
	for !r.eof() {
		tag, err := r.readVarint()
		if err != nil {
			break
		}
		fieldNum := tag >> 3
		wireType := tag & 7
		switch {
		case fieldNum == 1 && wireType == 2:
			if b, err := r.readBytes(); err == nil {
				v.TripID, v.RouteID = decodeTripDescriptor(b)
			}
		case fieldNum == 2 && wireType == 2:
			if b, err := r.readBytes(); err == nil {
				v.Lat, v.Lon, v.Bearing, v.SpeedMS = decodePosition(b)
			}
		case fieldNum == 5 && wireType == 0:
			if ts, err := r.readVarint(); err == nil {
				v.Timestamp = int64(ts)
			}
		case fieldNum == 7 && wireType == 2:
			if b, err := r.readBytes(); err == nil {
				v.StopID = string(b)
			}
		case fieldNum == 8 && wireType == 2:
			if b, err := r.readBytes(); err == nil {
				v.VehicleID, v.VehicleLabel = decodeVehicleDescriptor(b)
			}
		default:
			if err := r.skipField(wireType); err != nil {
				return v
			}
		}
	}
	return v
}

func decodeStopTimeEvent(data []byte) (delaySec int32, hasDelay bool) {
	r := &pbReader{b: data}
	for !r.eof() {
		tag, err := r.readVarint()
		if err != nil {
			break
		}
		fieldNum := tag >> 3
		wireType := tag & 7
		if fieldNum == 1 && wireType == 0 {
			if v, err := r.readVarint(); err == nil {
				delaySec = int32(v)
				hasDelay = true
			}
		} else {
			if err := r.skipField(wireType); err != nil {
				break
			}
		}
	}
	return delaySec, hasDelay
}

func decodeStopTimeUpdate(data []byte) gtfsRTStopDelay {
	r := &pbReader{b: data}
	var out gtfsRTStopDelay
	for !r.eof() {
		tag, err := r.readVarint()
		if err != nil {
			break
		}
		fieldNum := tag >> 3
		wireType := tag & 7
		switch {
		case fieldNum == 1 && wireType == 0:
			if v, err := r.readVarint(); err == nil {
				out.StopSequence = int32(v)
			}
		case fieldNum == 4 && wireType == 2:
			if b, err := r.readBytes(); err == nil {
				out.StopID = string(b)
			}
		case (fieldNum == 2 || fieldNum == 3) && wireType == 2:
			if b, err := r.readBytes(); err == nil {
				if d, ok := decodeStopTimeEvent(b); ok {
					out.DelaySec = d
					out.HasDelay = true
				}
			}
		default:
			if err := r.skipField(wireType); err != nil {
				return out
			}
		}
	}
	return out
}

func decodeTripUpdate(data []byte) gtfsRTTripUpdate {
	r := &pbReader{b: data}
	var out gtfsRTTripUpdate
	for !r.eof() {
		tag, err := r.readVarint()
		if err != nil {
			break
		}
		fieldNum := tag >> 3
		wireType := tag & 7
		switch {
		case fieldNum == 1 && wireType == 2:
			if b, err := r.readBytes(); err == nil {
				out.TripID, out.RouteID = decodeTripDescriptor(b)
			}
		case fieldNum == 2 && wireType == 2:
			if b, err := r.readBytes(); err == nil {
				stu := decodeStopTimeUpdate(b)
				if stu.HasDelay {
					out.StopUpdates = append(out.StopUpdates, stu)
					if !out.HasDelay {
						out.DelaySec = stu.DelaySec
						out.HasDelay = true
					}
				}
			}
		case fieldNum == 5 && wireType == 0:
			if v, err := r.readVarint(); err == nil {
				out.DelaySec = int32(v)
				out.HasDelay = true
			}
		default:
			if err := r.skipField(wireType); err != nil {
				return out
			}
		}
	}
	return out
}
