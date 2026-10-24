package auth

import (
	"context"
	"errors"
	"fmt"
	"net"
	"time"

	controldomainruntime "github.com/zightch/frp/frps/internal/control/domain/runtime"
	controlprotocolerrors "github.com/zightch/frp/frps/internal/control/protocol/errors"
	controlrepo "github.com/zightch/frp/frps/internal/control/repo"
	"github.com/zightch/frp/frps/pkg/protocol"
)

type Repository interface {
	LoadGroupRuntimeByClientID(ctx context.Context, clientID [16]byte) (controldomainruntime.GroupRuntime, error)
}

type FrameReader interface {
	ReadFrame(conn net.Conn) (protocol.Frame, error)
}

type FrameReaderFunc func(conn net.Conn) (protocol.Frame, error)

func (fn FrameReaderFunc) ReadFrame(conn net.Conn) (protocol.Frame, error) {
	return fn(conn)
}

type AuthenticateOptions struct {
	Conn             net.Conn
	ExpectedClientID [16]byte
	Reader           FrameReader
	Writer           controlprotocolerrors.FrameWriter
	Repository       Repository
	Challenges       *ChallengeService
	ReadTimeout      time.Duration
	FailureDelay     func() time.Duration
	Sleep            func(time.Duration)
}

type Result struct {
	Begin           protocol.AuthBegin
	Finish          protocol.AuthFinish
	Group           controldomainruntime.GroupRuntime
	FinishRequestID uint32
}

func Authenticate(options AuthenticateOptions) (Result, error) {
	if options.Conn == nil {
		return Result{}, fmt.Errorf("control connection is nil")
	}
	if options.Reader == nil {
		return Result{}, fmt.Errorf("auth frame reader is nil")
	}
	if options.Writer == nil {
		return Result{}, fmt.Errorf("auth frame writer is nil")
	}
	if options.Repository == nil {
		return Result{}, fmt.Errorf("auth repository is nil")
	}
	if options.Challenges == nil {
		return Result{}, fmt.Errorf("auth challenge service is nil")
	}

	beginFrame, err := options.Reader.ReadFrame(options.Conn)
	if err != nil {
		return Result{}, controlprotocolerrors.ReplyProtocolError(options.Writer, beginFrame, err)
	}
	begin, err := DecodeAuthBeginFrame(beginFrame, options.ExpectedClientID)
	if err != nil {
		return Result{}, controlprotocolerrors.ReplyProtocolError(options.Writer, beginFrame, err)
	}

	issued, err := options.Challenges.Issue(begin.ClientID)
	if err != nil {
		return Result{}, err
	}
	challengeBody, err := protocol.MarshalAuthChallenge(issued.Frame)
	if err != nil {
		return Result{}, err
	}
	if err := options.Writer.WriteFrame(protocol.Frame{
		Type:      protocol.TypeAuthChallenge,
		RequestID: beginFrame.RequestID,
		Body:      challengeBody,
	}); err != nil {
		return Result{}, err
	}

	finishFrame, err := options.Reader.ReadFrame(options.Conn)
	if err != nil {
		return Result{}, controlprotocolerrors.ReplyProtocolError(options.Writer, finishFrame, err)
	}
	finish, err := DecodeAuthFinishFrame(finishFrame)
	if err != nil {
		return Result{}, controlprotocolerrors.ReplyProtocolError(options.Writer, finishFrame, err)
	}

	salt, err := options.Challenges.VerifyToken(finish.Token, issued.ConnectionID, begin.ClientID)
	if err != nil {
		return Result{}, failUnified(options, finishFrame.RequestID)
	}

	ctx, cancel := context.WithTimeout(context.Background(), options.ReadTimeout)
	group, err := options.Repository.LoadGroupRuntimeByClientID(ctx, begin.ClientID)
	cancel()
	if err != nil {
		switch {
		case errors.Is(err, controlrepo.ErrGroupNotFound):
			return Result{}, failUnified(options, finishFrame.RequestID)
		default:
			return Result{}, err
		}
	}
	if !VerifyProof(group.ClientSecretHash, salt, finish.Proof) {
		return Result{}, failUnified(options, finishFrame.RequestID)
	}
	if !group.Enabled {
		return Result{}, controlprotocolerrors.ReplyError(
			options.Writer,
			finishFrame.RequestID,
			0,
			protocol.ErrorCodeAuthGroupDisabled,
			"proxy group is disabled",
		)
	}

	return Result{
		Begin:           begin,
		Finish:          finish,
		Group:           group,
		FinishRequestID: finishFrame.RequestID,
	}, nil
}

func failUnified(options AuthenticateOptions, requestID uint32) error {
	if options.FailureDelay != nil {
		if delay := options.FailureDelay(); delay > 0 && options.Sleep != nil {
			options.Sleep(delay)
		}
	}
	return controlprotocolerrors.ReplyError(
		options.Writer,
		requestID,
		0,
		protocol.ErrorCodeAuthFailed,
		"login failed",
	)
}
