package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBodiesRoundTripByteForByteAsXMLAndFormsAndToTheSameJSON(t *testing.T) {
	t.Parallel()
	xml := `<A xmlns="x"><B>1</B><C><D>two words</D></C></A>`
	assert.Equal(t, xml, joinBody("text/xml", splitBody("text/xml", []byte(xml))))
	form := "Action=DescribeListeners&LoadBalancerArn=arn%3Aaws%3Aelasticloadbalancing&Version=2015-12-01"
	assert.Equal(t, form, joinBody("application/x-www-form-urlencoded", splitBody("application/x-www-form-urlencoded", []byte(form))))
	_, a := canonicalBody("application/x-amz-json-1.1", "Logs_20140328.DescribeLogGroups", []byte(`{"limit":50,"logGroupNamePrefix":"/aws"}`))
	joined := joinBody("application/x-amz-json-1.1", splitBody("application/x-amz-json-1.1", []byte(`{"limit":50,"logGroupNamePrefix":"/aws"}`)))
	canonical, b := canonicalBody("application/x-amz-json-1.1", "Logs_20140328.DescribeLogGroups", []byte(joined))
	again, _ := canonicalBody("application/x-amz-json-1.1", "Logs_20140328.DescribeLogGroups", []byte(`{"logGroupNamePrefix":"/aws","limit":50}`))
	assert.Equal(t, "DescribeLogGroups", a)
	assert.Equal(t, a, b)
	assert.Equal(t, canonical, again, "the order of the members of a request does not matter")
}

func recordedCall(operation string, extra string, answer string) exchange {
	return exchange{
		Service: "ec2", Region: "eu-west-1", Operation: operation, Origin: originFloci,
		Request:  exchangeRequest{Method: "POST", Path: "/", ContentType: "application/x-www-form-urlencoded", Body: []string{"Action=" + operation + "&" + extra + "Version=1"}},
		Response: exchangeResponse{Status: 200, ContentType: "text/xml", Body: []string{answer}},
	}
}

func ask(t *testing.T, server *replay, body string) (int, string) {
	t.Helper()
	request := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("Authorization", "AWS4-HMAC-SHA256 Credential=key/20261214/eu-west-1/ec2/aws4_request, SignedHeaders=host, Signature=00")
	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	return recorder.Code, recorder.Body.String()
}

func TestReplayAnswersAChangedRequestOnlyWhenOneExchangeWasRecordedForTheCall(t *testing.T) {
	t.Parallel()
	server := newReplay([]exchange{
		recordedCall("DescribeInstances", "", "<instances/>"),
		recordedCall("DescribeVolumes", "VolumeId.1=vol-1&", "<volume-1/>"),
		recordedCall("DescribeVolumes", "VolumeId.1=vol-2&", "<volume-2/>"),
	})
	code, body := ask(t, server, "Version=1&Action=DescribeVolumes&VolumeId.1=vol-2")
	require.Equal(t, http.StatusOK, code)
	assert.Equal(t, "<volume-2/>", body, "the parameters of the request name the exchange, whatever their order")
	code, body = ask(t, server, "Action=DescribeInstances&Version=1&MaxResults=5")
	require.Equal(t, http.StatusOK, code)
	assert.Equal(t, "<instances/>", body, "a call with one recorded exchange is answered when the plugin asks for one thing more")
	code, _ = ask(t, server, "Action=DescribeVolumes&Version=1&VolumeId.1=vol-3")
	assert.Equal(t, http.StatusBadRequest, code, "a call with two recorded exchanges is not guessed")
	assert.Len(t, server.unmatched, 1)
}
