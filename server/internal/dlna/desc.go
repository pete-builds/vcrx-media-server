package dlna

import (
	"strings"
)

// deviceDescription is the root device document at LOCATION. Its URLs are
// relative, so they resolve against whichever address the client used.
func deviceDescription(name, version, uuid string) string {
	if name == "" {
		name = "VCRX"
	}
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="utf-8"?>
<root xmlns="urn:schemas-upnp-org:device-1-0" xmlns:dlna="urn:schemas-dlna-org:device-1-0">
<specVersion><major>1</major><minor>0</minor></specVersion>
<device>
<deviceType>` + deviceType + `</deviceType>
<friendlyName>` + esc(name) + `</friendlyName>
<manufacturer>VCRX</manufacturer>
<manufacturerURL>https://github.com/vcrx-media/vcrx-media-server</manufacturerURL>
<modelDescription>VCRX Media Server</modelDescription>
<modelName>VCRX Media Server</modelName>
<modelNumber>` + esc(version) + `</modelNumber>
<serialNumber>` + esc(uuid) + `</serialNumber>
<UDN>uuid:` + esc(uuid) + `</UDN>
<dlna:X_DLNADOC>DMS-1.50</dlna:X_DLNADOC>
<iconList>
<icon><mimetype>image/png</mimetype><width>64</width><height>64</height><depth>32</depth><url>/dlna/icon/64.png</url></icon>
<icon><mimetype>image/png</mimetype><width>192</width><height>192</height><depth>32</depth><url>/dlna/icon/192.png</url></icon>
</iconList>
<serviceList>
`)
	for _, sv := range []struct{ typ, id, key string }{
		{cdsType, "urn:upnp-org:serviceId:ContentDirectory", "cds"},
		{cmsType, "urn:upnp-org:serviceId:ConnectionManager", "cms"},
		{mrrType, "urn:microsoft.com:serviceId:X_MS_MediaReceiverRegistrar", "mrr"},
	} {
		b.WriteString("<service><serviceType>" + sv.typ + "</serviceType><serviceId>" + sv.id + "</serviceId>" +
			"<SCPDURL>/dlna/scpd/" + sv.key + "</SCPDURL><controlURL>/dlna/control/" + sv.key + "</controlURL>" +
			"<eventSubURL>/dlna/event/" + sv.key + "</eventSubURL></service>\n")
	}
	b.WriteString("</serviceList>\n</device>\n</root>\n")
	return b.String()
}

// serviceTypes maps the URL key of each service to its type.
var serviceTypes = map[string]string{"cds": cdsType, "cms": cmsType, "mrr": mrrType}

type scpdArg struct{ name, dir, rel string }

type scpdAction struct {
	name string
	args []scpdArg
}

type scpdVar struct {
	name, typ string
	events    bool
	allowed   []string
}

func in(name, rel string) scpdArg  { return scpdArg{name, "in", rel} }
func out(name, rel string) scpdArg { return scpdArg{name, "out", rel} }

func scpdXML(actions []scpdAction, vars []scpdVar) string {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="utf-8"?>
<scpd xmlns="urn:schemas-upnp-org:service-1-0">
<specVersion><major>1</major><minor>0</minor></specVersion>
<actionList>
`)
	for _, a := range actions {
		b.WriteString("<action><name>" + a.name + "</name><argumentList>")
		for _, g := range a.args {
			b.WriteString("<argument><name>" + g.name + "</name><direction>" + g.dir + "</direction><relatedStateVariable>" +
				g.rel + "</relatedStateVariable></argument>")
		}
		b.WriteString("</argumentList></action>\n")
	}
	b.WriteString("</actionList>\n<serviceStateTable>\n")
	for _, v := range vars {
		ev := "no"
		if v.events {
			ev = "yes"
		}
		b.WriteString(`<stateVariable sendEvents="` + ev + `"><name>` + v.name + "</name><dataType>" + v.typ + "</dataType>")
		if len(v.allowed) > 0 {
			b.WriteString("<allowedValueList>")
			for _, a := range v.allowed {
				b.WriteString("<allowedValue>" + a + "</allowedValue>")
			}
			b.WriteString("</allowedValueList>")
		}
		b.WriteString("</stateVariable>\n")
	}
	b.WriteString("</serviceStateTable>\n</scpd>\n")
	return b.String()
}

var scpdDocs = map[string]string{
	"cds": scpdXML([]scpdAction{
		{"GetSearchCapabilities", []scpdArg{out("SearchCaps", "SearchCapabilities")}},
		{"GetSortCapabilities", []scpdArg{out("SortCaps", "SortCapabilities")}},
		{"GetSystemUpdateID", []scpdArg{out("Id", "SystemUpdateID")}},
		{"Browse", []scpdArg{
			in("ObjectID", "A_ARG_TYPE_ObjectID"), in("BrowseFlag", "A_ARG_TYPE_BrowseFlag"), in("Filter", "A_ARG_TYPE_Filter"),
			in("StartingIndex", "A_ARG_TYPE_Index"), in("RequestedCount", "A_ARG_TYPE_Count"), in("SortCriteria", "A_ARG_TYPE_SortCriteria"),
			out("Result", "A_ARG_TYPE_Result"), out("NumberReturned", "A_ARG_TYPE_Count"), out("TotalMatches", "A_ARG_TYPE_Count"),
			out("UpdateID", "A_ARG_TYPE_UpdateID"),
		}},
	}, []scpdVar{
		{name: "SearchCapabilities", typ: "string"},
		{name: "SortCapabilities", typ: "string"},
		{name: "SystemUpdateID", typ: "ui4", events: true},
		{name: "A_ARG_TYPE_ObjectID", typ: "string"},
		{name: "A_ARG_TYPE_Result", typ: "string"},
		{name: "A_ARG_TYPE_BrowseFlag", typ: "string", allowed: []string{"BrowseMetadata", "BrowseDirectChildren"}},
		{name: "A_ARG_TYPE_Filter", typ: "string"},
		{name: "A_ARG_TYPE_SortCriteria", typ: "string"},
		{name: "A_ARG_TYPE_Index", typ: "ui4"},
		{name: "A_ARG_TYPE_Count", typ: "ui4"},
		{name: "A_ARG_TYPE_UpdateID", typ: "ui4"},
	}),
	"cms": scpdXML([]scpdAction{
		{"GetProtocolInfo", []scpdArg{out("Source", "SourceProtocolInfo"), out("Sink", "SinkProtocolInfo")}},
		{"GetCurrentConnectionIDs", []scpdArg{out("ConnectionIDs", "CurrentConnectionIDs")}},
		{"GetCurrentConnectionInfo", []scpdArg{
			in("ConnectionID", "A_ARG_TYPE_ConnectionID"),
			out("RcsID", "A_ARG_TYPE_RcsID"), out("AVTransportID", "A_ARG_TYPE_AVTransportID"),
			out("ProtocolInfo", "A_ARG_TYPE_ProtocolInfo"), out("PeerConnectionManager", "A_ARG_TYPE_ConnectionManager"),
			out("PeerConnectionID", "A_ARG_TYPE_ConnectionID"), out("Direction", "A_ARG_TYPE_Direction"),
			out("Status", "A_ARG_TYPE_ConnectionStatus"),
		}},
	}, []scpdVar{
		{name: "SourceProtocolInfo", typ: "string", events: true},
		{name: "SinkProtocolInfo", typ: "string", events: true},
		{name: "CurrentConnectionIDs", typ: "string", events: true},
		{name: "A_ARG_TYPE_ConnectionStatus", typ: "string", allowed: []string{"OK", "ContentFormatMismatch", "InsufficientBandwidth", "UnreliableChannel", "Unknown"}},
		{name: "A_ARG_TYPE_ConnectionManager", typ: "string"},
		{name: "A_ARG_TYPE_Direction", typ: "string", allowed: []string{"Input", "Output"}},
		{name: "A_ARG_TYPE_ProtocolInfo", typ: "string"},
		{name: "A_ARG_TYPE_ConnectionID", typ: "i4"},
		{name: "A_ARG_TYPE_AVTransportID", typ: "i4"},
		{name: "A_ARG_TYPE_RcsID", typ: "i4"},
	}),
	"mrr": scpdXML([]scpdAction{
		{"IsAuthorized", []scpdArg{in("DeviceID", "A_ARG_TYPE_DeviceID"), out("Result", "A_ARG_TYPE_Result")}},
		{"RegisterDevice", []scpdArg{in("RegistrationReqMsg", "A_ARG_TYPE_RegistrationReqMsg"), out("RegistrationRespMsg", "A_ARG_TYPE_RegistrationRespMsg")}},
		{"IsValidated", []scpdArg{in("DeviceID", "A_ARG_TYPE_DeviceID"), out("Result", "A_ARG_TYPE_Result")}},
	}, []scpdVar{
		{name: "A_ARG_TYPE_DeviceID", typ: "string"},
		{name: "A_ARG_TYPE_Result", typ: "int"},
		{name: "A_ARG_TYPE_RegistrationReqMsg", typ: "bin.base64"},
		{name: "A_ARG_TYPE_RegistrationRespMsg", typ: "bin.base64"},
		{name: "AuthorizationGrantedUpdateID", typ: "ui4", events: true},
		{name: "AuthorizationDeniedUpdateID", typ: "ui4", events: true},
		{name: "ValidationSucceededUpdateID", typ: "ui4", events: true},
		{name: "ValidationRevokedUpdateID", typ: "ui4", events: true},
	}),
}
