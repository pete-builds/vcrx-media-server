package dlna

import (
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
)

// Limits on a SOAP request. A real Browse is a few hundred bytes.
const (
	maxSOAPBody  = 64 << 10
	maxSOAPArgs  = 32
	maxArgLen    = 8 << 10
	maxSOAPDepth = 6
)

var errBadSOAP = errors.New("malformed SOAP request")

// parseSOAP reads Envelope > Body > Action > arguments. It refuses any
// DOCTYPE (so no entity can be declared, let alone expanded), any entity the
// XML standard does not predefine, nesting deeper than a SOAP call needs, and
// more or longer arguments than any action takes. The caller bounds the body.
func parseSOAP(r io.Reader) (action string, args map[string]string, err error) {
	dec := xml.NewDecoder(r)
	dec.Strict = true
	args = map[string]string{}
	depth := 0
	var arg string
	var val strings.Builder
	sawBody := false
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", nil, errBadSOAP
		}
		switch t := tok.(type) {
		case xml.Directive:
			return "", nil, errBadSOAP
		case xml.ProcInst:
			if t.Target != "xml" {
				return "", nil, errBadSOAP
			}
		case xml.StartElement:
			depth++
			if depth > maxSOAPDepth {
				return "", nil, errBadSOAP
			}
			switch depth {
			case 1:
				if t.Name.Local != "Envelope" {
					return "", nil, errBadSOAP
				}
			case 2:
				if t.Name.Local == "Body" {
					sawBody = true
				}
			case 3:
				if sawBody && action == "" {
					action = t.Name.Local
				}
			case 4:
				if action == "" {
					continue
				}
				if len(args) >= maxSOAPArgs {
					return "", nil, errBadSOAP
				}
				arg = t.Name.Local
				val.Reset()
			}
		case xml.CharData:
			if depth == 4 && arg != "" {
				if val.Len()+len(t) > maxArgLen {
					return "", nil, errBadSOAP
				}
				val.Write(t)
			}
		case xml.EndElement:
			if depth == 4 && arg != "" {
				args[arg] = val.String()
				arg = ""
			}
			depth--
		}
	}
	if action == "" || depth != 0 {
		return "", nil, errBadSOAP
	}
	return action, args, nil
}

// upnpError is a UPnP action failure, sent as a SOAP fault.
type upnpError struct {
	code int
	desc string
}

var (
	errInvalidAction = &upnpError{401, "Invalid Action"}
	errInvalidArgs   = &upnpError{402, "Invalid Args"}
	errNoSuchObject  = &upnpError{701, "No such object"}
	errNoContainer   = &upnpError{710, "No such container"}
	errCannotProcess = &upnpError{720, "Cannot process the request"}
	errInvalidConnID = &upnpError{706, "Invalid connection reference"}
)

func (e *upnpError) Error() string { return e.desc }

const soapHead = `<?xml version="1.0" encoding="utf-8"?>` +
	`<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" s:encodingStyle="http://schemas.xmlsoap.org/soap/encoding/"><s:Body>`
const soapTail = `</s:Body></s:Envelope>`

func writeFault(w http.ResponseWriter, e *upnpError) {
	writeXML(w, http.StatusInternalServerError, soapHead+`<s:Fault><faultcode>s:Client</faultcode><faultstring>UPnPError</faultstring>`+
		`<detail><UPnPError xmlns="urn:schemas-upnp-org:control-1-0"><errorCode>`+strconv.Itoa(e.code)+`</errorCode>`+
		`<errorDescription>`+e.desc+`</errorDescription></UPnPError></detail></s:Fault>`+soapTail)
}

// kv is one output argument, in the order the action defines.
type kv struct{ k, v string }

func writeResponse(w http.ResponseWriter, serviceType, action string, outArgs []kv) {
	var b strings.Builder
	b.WriteString(soapHead + `<u:` + action + `Response xmlns:u="` + serviceType + `">`)
	for _, a := range outArgs {
		b.WriteString("<" + a.k + ">" + esc(a.v) + "</" + a.k + ">")
	}
	b.WriteString(`</u:` + action + `Response>` + soapTail)
	setRaw(w.Header(), "EXT", "")
	writeXML(w, http.StatusOK, b.String())
}

// esc escapes text for XML. Characters XML cannot carry become U+FFFD.
func esc(s string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

// soapAction reads the SOAPACTION header: "<service type>#<action>".
func soapAction(h string) (serviceType, action string, ok bool) {
	h = strings.Trim(strings.TrimSpace(h), `"`)
	i := strings.LastIndexByte(h, '#')
	if i <= 0 || i == len(h)-1 {
		return "", "", false
	}
	return h[:i], h[i+1:], true
}

func (s *Service) control(w http.ResponseWriter, r *http.Request) {
	svcType, ok := serviceTypes[r.PathValue("svc")]
	if !ok {
		http.NotFound(w, r)
		return
	}
	hdrType, hdrAction, ok := soapAction(r.Header.Get("SOAPACTION"))
	if !ok || hdrType != svcType {
		writeFault(w, errInvalidAction)
		return
	}
	action, args, err := parseSOAP(http.MaxBytesReader(w, r.Body, maxSOAPBody))
	if err != nil || action != hdrAction {
		writeFault(w, errInvalidAction)
		return
	}
	switch svcType {
	case cdsType:
		s.contentDirectory(w, r, action, args)
	case cmsType:
		s.connectionManager(w, action, args)
	case mrrType:
		switch action {
		case "IsAuthorized", "IsValidated":
			writeResponse(w, svcType, action, []kv{{"Result", "1"}})
		case "RegisterDevice":
			writeResponse(w, svcType, action, []kv{{"RegistrationRespMsg", ""}})
		default:
			writeFault(w, errInvalidAction)
		}
	}
}

func (s *Service) connectionManager(w http.ResponseWriter, action string, args map[string]string) {
	switch action {
	case "GetProtocolInfo":
		writeResponse(w, cmsType, action, []kv{{"Source", sourceProtocolInfo()}, {"Sink", ""}})
	case "GetCurrentConnectionIDs":
		writeResponse(w, cmsType, action, []kv{{"ConnectionIDs", "0"}})
	case "GetCurrentConnectionInfo":
		if strings.TrimSpace(args["ConnectionID"]) != "0" {
			writeFault(w, errInvalidConnID)
			return
		}
		writeResponse(w, cmsType, action, []kv{{"RcsID", "-1"}, {"AVTransportID", "-1"}, {"ProtocolInfo", ""},
			{"PeerConnectionManager", ""}, {"PeerConnectionID", "-1"}, {"Direction", "Output"}, {"Status", "OK"}})
	default:
		writeFault(w, errInvalidAction)
	}
}

func (s *Service) contentDirectory(w http.ResponseWriter, r *http.Request, action string, args map[string]string) {
	update := strconv.FormatUint(uint64(s.systemUpdateID(r.Context())), 10)
	switch action {
	case "GetSearchCapabilities":
		writeResponse(w, cdsType, action, []kv{{"SearchCaps", ""}})
	case "GetSortCapabilities":
		writeResponse(w, cdsType, action, []kv{{"SortCaps", ""}})
	case "GetSystemUpdateID":
		writeResponse(w, cdsType, action, []kv{{"Id", update}})
	case "Browse":
		start, err1 := strconv.ParseUint(strings.TrimSpace(args["StartingIndex"]), 10, 32)
		count, err2 := strconv.ParseUint(strings.TrimSpace(args["RequestedCount"]), 10, 32)
		if err1 != nil || err2 != nil {
			writeFault(w, errInvalidArgs)
			return
		}
		b := browser{db: s.opt.DB, base: baseURL(r), art: s.opt.Art != nil}
		var objs []object
		var total int
		var err error
		switch args["BrowseFlag"] {
		case "BrowseMetadata":
			var o object
			o, err = b.metadata(r.Context(), args["ObjectID"])
			objs, total = []object{o}, 1
		case "BrowseDirectChildren":
			objs, total, err = b.children(r.Context(), args["ObjectID"], int(start), int(count))
		default:
			writeFault(w, errInvalidArgs)
			return
		}
		if err != nil {
			var ue *upnpError
			if !errors.As(err, &ue) {
				s.opt.Log.Error("DLNA: browse", "object", args["ObjectID"], "err", err)
				ue = errCannotProcess
			}
			writeFault(w, ue)
			return
		}
		writeResponse(w, cdsType, action, []kv{{"Result", didl(b.base, objs)}, {"NumberReturned", strconv.Itoa(len(objs))},
			{"TotalMatches", strconv.Itoa(total)}, {"UpdateID", update}})
	default:
		writeFault(w, errInvalidAction)
	}
}
