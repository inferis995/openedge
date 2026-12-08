package otwire

import "strconv"

// BACnet/IP: BVLC (0x81, function, length), NPDU (version, control,
// optional destination and source networks, hop count), APDU (type in the
// high nibble). Confirmed and unconfirmed requests are counted.

var bacnetConfirmed = map[int]fn{
	0: {"acknowledgeAlarm", CatWrite}, 1: {"confirmedCOVNotification", CatMonitor}, 2: {"confirmedEventNotification", CatMonitor},
	3: {"getAlarmSummary", CatRead}, 4: {"getEnrollmentSummary", CatRead}, 5: {"subscribeCOV", CatRead}, 6: {"atomicReadFile", CatRead},
	7: {"atomicWriteFile", CatProgram}, 8: {"addListElement", CatWrite}, 9: {"removeListElement", CatWrite}, 10: {"createObject", CatWrite},
	11: {"deleteObject", CatWrite}, 12: {"readProperty", CatRead}, 14: {"readPropertyMultiple", CatRead}, 15: {"writeProperty", CatWrite},
	16: {"writePropertyMultiple", CatWrite}, 17: {"deviceCommunicationControl", CatControl}, 18: {"confirmedPrivateTransfer", CatOther},
	19: {"confirmedTextMessage", CatOther}, 20: {"reinitializeDevice", CatControl}, 21: {"vtOpen", CatSession}, 22: {"vtClose", CatSession},
	23: {"vtData", CatOther}, 26: {"readRange", CatRead}, 27: {"lifeSafetyOperation", CatControl}, 28: {"subscribeCOVProperty", CatRead},
	29: {"getEventInformation", CatRead},
}

var bacnetUnconfirmed = map[int]fn{
	0: {"i-Am", CatDiscovery}, 1: {"i-Have", CatDiscovery}, 2: {"unconfirmedCOVNotification", CatMonitor},
	3: {"unconfirmedEventNotification", CatMonitor}, 4: {"unconfirmedPrivateTransfer", CatOther}, 5: {"unconfirmedTextMessage", CatOther},
	6: {"timeSynchronization", CatWrite}, 7: {"who-Has", CatDiscovery}, 8: {"who-Is", CatDiscovery}, 9: {"utcTimeSynchronization", CatWrite},
	10: {"writeGroup", CatWrite},
}

// DecodeBACnet reads the service of a BACnet/IP datagram.
//
//nolint:gocyclo // BVLC, NPDU and APDU, field by field
func DecodeBACnet(p []byte) []Op {
	if len(p) < 4 || p[0] != 0x81 {
		return nil
	}
	var o ops
	var npdu []byte
	switch p[1] {
	case 0x0A, 0x0B:
		npdu = p[4:]
	case 0x04:
		if len(p) < 10 {
			return nil
		}
		npdu = p[10:]
	default:
		o.add("bvlc:"+hex(int(p[1])), "BVLC function "+hex(int(p[1])), CatSession, -1)
		return o.list
	}
	if len(npdu) < 2 || npdu[0] != 0x01 {
		return nil
	}
	ctrl := npdu[1]
	i := 2
	if ctrl&0x20 != 0 { // destination
		if len(npdu) < i+3 {
			return nil
		}
		i += 3 + int(npdu[i+2])
	}
	if ctrl&0x08 != 0 { // source
		if len(npdu) < i+3 {
			return nil
		}
		i += 3 + int(npdu[i+2])
	}
	if ctrl&0x20 != 0 {
		i++ // hop count
	}
	if ctrl&0x80 != 0 {
		if i < len(npdu) {
			o.add("nl:"+hex(int(npdu[i])), "Network layer message "+hex(int(npdu[i])), CatDiscovery, -1)
		}
		return o.list
	}
	if i >= len(npdu) {
		return nil
	}
	apdu := npdu[i:]
	switch apdu[0] >> 4 {
	case 0:
		j := 3
		if apdu[0]&0x08 != 0 { // segmented: sequence number and window
			j = 5
		}
		if len(apdu) <= j {
			return nil
		}
		s := int(apdu[j])
		if x, ok := bacnetConfirmed[s]; ok {
			o.add("c:"+strconv.Itoa(s), x.name, x.cat, -1)
		} else {
			o.add("c:"+strconv.Itoa(s), "confirmed service "+strconv.Itoa(s), CatOther, -1)
		}
	case 1:
		if len(apdu) < 2 {
			return nil
		}
		s := int(apdu[1])
		if x, ok := bacnetUnconfirmed[s]; ok {
			o.add("u:"+strconv.Itoa(s), x.name, x.cat, -1)
		} else {
			o.add("u:"+strconv.Itoa(s), "unconfirmed service "+strconv.Itoa(s), CatOther, -1)
		}
	}
	return o.list
}
